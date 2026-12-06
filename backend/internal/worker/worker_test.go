package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
	"github.com/kkxrthik/perfor_sas/backend/internal/database"
	"github.com/kkxrthik/perfor_sas/backend/internal/k6runner"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
	"github.com/kkxrthik/perfor_sas/backend/internal/security"
	"github.com/kkxrthik/perfor_sas/backend/internal/service"
)

type stubResolver struct {
	ips map[string][]net.IPAddr
}

func (s *stubResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	res, ok := s.ips[host]
	if !ok {
		return nil, errors.New("unknown host")
	}
	return res, nil
}

type memJobRepo struct {
	mu   sync.Mutex
	jobs map[string]models.TestJob
	seq  int64
}

func newMemJobRepo() *memJobRepo {
	return &memJobRepo{jobs: make(map[string]models.TestJob)}
}

func (m *memJobRepo) Enqueue(_ context.Context, job models.TestJob, _ int) (models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seq++
	job.Status = models.JobStatusQueued
	job.CreatedAt = time.Unix(1700000000, m.seq*int64(time.Millisecond)).UTC()
	m.jobs[job.ID] = job
	return job, nil
}

func (m *memJobRepo) ListByUser(_ context.Context, userID string) ([]models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	res := make([]models.TestJob, 0)
	for _, j := range m.jobs {
		if j.UserID == userID {
			res = append(res, j)
		}
	}
	return res, nil
}

func (m *memJobRepo) GetByID(_ context.Context, id string) (models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	if !ok {
		return models.TestJob{}, repository.ErrTestJobNotFound
	}
	return j, nil
}

func (m *memJobRepo) ClaimNextJob(_ context.Context, _, _ int) (models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var queued []models.TestJob
	for _, j := range m.jobs {
		if j.Status == models.JobStatusQueued {
			queued = append(queued, j)
		}
	}
	if len(queued) == 0 {
		return models.TestJob{}, repository.ErrNoQueuedJobs
	}
	sort.Slice(queued, func(i, j int) bool {
		return queued[i].CreatedAt.Before(queued[j].CreatedAt)
	})
	chosen := queued[0]
	now := time.Now().UTC()
	chosen.Status = models.JobStatusRunning
	chosen.StartedAt = &now
	m.jobs[chosen.ID] = chosen
	return chosen, nil
}

func (m *memJobRepo) CancelByOwner(_ context.Context, jobID, userID string) (models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[jobID]
	if !ok {
		return models.TestJob{}, repository.ErrTestJobNotFound
	}
	if j.UserID != userID {
		return models.TestJob{}, repository.ErrJobForbidden
	}
	if !models.CanTransition(j.Status, models.JobStatusCancelled) {
		return models.TestJob{}, repository.ErrInvalidJobTransition
	}
	now := time.Now().UTC()
	j.Status = models.JobStatusCancelled
	j.CompletedAt = &now
	m.jobs[jobID] = j
	return j, nil
}

func (m *memJobRepo) TransitionStatus(_ context.Context, jobID string, from, to models.JobStatus, errMsg string) (models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[jobID]
	if !ok {
		return models.TestJob{}, repository.ErrTestJobNotFound
	}
	if j.Status != from || !models.CanTransition(from, to) {
		return models.TestJob{}, repository.ErrInvalidJobTransition
	}
	j.Status = to
	j.ErrorMessage = errMsg
	if to.IsTerminal() {
		now := time.Now().UTC()
		j.CompletedAt = &now
	}
	m.jobs[jobID] = j
	return j, nil
}

func (m *memJobRepo) SaveExecutionResult(
	_ context.Context,
	jobID string,
	to models.JobStatus,
	stdout, stderr string,
	exitCode *int,
	errorMessage string,
) (models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[jobID]
	if !ok {
		return models.TestJob{}, repository.ErrTestJobNotFound
	}
	j.Stdout = stdout
	j.Stderr = stderr
	j.ExitCode = exitCode
	if j.Status != models.JobStatusCancelled {
		j.Status = to
		if errorMessage != "" {
			j.ErrorMessage = errorMessage
		}
	}
	if j.CompletedAt == nil {
		now := time.Now().UTC()
		j.CompletedAt = &now
	}
	m.jobs[jobID] = j
	return j, nil
}

type stubExecutor struct {
	fn func(ctx context.Context, spec k6runner.ExecutionSpec) k6runner.RunResult
}

func (s stubExecutor) Run(ctx context.Context, spec k6runner.ExecutionSpec) k6runner.RunResult {
	return s.fn(ctx, spec)
}

func TestWorkerProcessesJobDecryptsAuthAndSavesOutput(t *testing.T) {
	repo := newMemJobRepo()
	resolver := &stubResolver{
		ips: map[string][]net.IPAddr{
			"test.k6.io": {{IP: net.ParseIP("93.184.216.34")}},
		},
	}
	validator := security.NewURLValidatorWithResolver(resolver, time.Second)
	cipher, err := security.NewSecretCipher("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("NewSecretCipher() error: %v", err)
	}

	limits := config.TestLimitsConfig{
		MaxVirtualUsers:          50,
		MaxTestDurationSeconds:   120,
		MaxRequestTimeoutSeconds: 30,
		MaxRequestSizeBytes:      4096,
		MaxActiveJobsPerUser:     5,
		MaxConcurrentJobsGlobal:  2,
		MaxConcurrentJobsPerUser: 2,
	}

	cfgSvc := service.NewTestConfigService(nil, validator, cipher, limits)
	jobSvc := service.NewTestJobService(repo, nil, cfgSvc, limits)

	var capturedSpec k6runner.ExecutionSpec
	w := NewWorker(repo, cfgSvc, validator, stubExecutor{
		fn: func(_ context.Context, spec k6runner.ExecutionSpec) k6runner.RunResult {
			capturedSpec = spec
			return k6runner.RunResult{
				Stdout:   "k6 metrics ok",
				Stderr:   "warning stderr",
				ExitCode: 0,
			}
		},
	}, limits, 50*time.Millisecond, nil)

	userID := uuid.NewString()
	submitted, err := jobSvc.SubmitTest(context.Background(), userID, models.SubmitTestRequest{
		URL:             "https://test.k6.io/api",
		Method:          "POST",
		VirtualUsers:    8,
		DurationSeconds: 12,
		TimeoutSeconds:  4,
		Headers:         map[string]string{"Content-Type": "application/json"},
		Auth:            &models.TestAuthInput{Type: "bearer", Token: "secret-runtime-token"},
		Body:            `{"run":1}`,
	})
	if err != nil {
		t.Fatalf("SubmitTest() error: %v", err)
	}

	processed, err := w.ProcessNext(context.Background())
	if err != nil || !processed {
		t.Fatalf("ProcessNext() processed=%v err=%v", processed, err)
	}

	if capturedSpec.Headers["Authorization"] != "Bearer secret-runtime-token" {
		t.Errorf("worker did not inject decrypted Bearer token into ExecutionSpec: %v", capturedSpec.Headers)
	}

	saved, err := repo.GetByID(context.Background(), submitted.ID)
	if err != nil {
		t.Fatalf("GetByID() error: %v", err)
	}
	if saved.Status != models.JobStatusCompleted || saved.Stdout != "k6 metrics ok" || saved.Stderr != "warning stderr" {
		t.Fatalf("unexpected completed job state: %+v", saved)
	}
	if saved.ExitCode == nil || *saved.ExitCode != 0 {
		t.Fatalf("unexpected exit code: %v", saved.ExitCode)
	}
}

func TestWorkerBlocksDNSRebindingAndHandlesTimeoutAndCancel(t *testing.T) {
	repo := newMemJobRepo()
	resolver := &stubResolver{
		ips: map[string][]net.IPAddr{
			"rebind.example.com": {{IP: net.ParseIP("93.184.216.34")}},
		},
	}
	validator := security.NewURLValidatorWithResolver(resolver, time.Second)
	limits := config.TestLimitsConfig{
		MaxVirtualUsers:          50,
		MaxTestDurationSeconds:   120,
		MaxRequestTimeoutSeconds: 30,
		MaxRequestSizeBytes:      4096,
		MaxActiveJobsPerUser:     5,
		MaxConcurrentJobsGlobal:  2,
		MaxConcurrentJobsPerUser: 2,
	}
	cfgSvc := service.NewTestConfigService(nil, validator, nil, limits)
	jobSvc := service.NewTestJobService(repo, nil, cfgSvc, limits)

	userID := uuid.NewString()
	jobRebind, err := jobSvc.SubmitTest(context.Background(), userID, models.SubmitTestRequest{
		URL: "https://rebind.example.com/test", Method: "GET", VirtualUsers: 2, DurationSeconds: 5, TimeoutSeconds: 2,
	})
	if err != nil {
		t.Fatalf("SubmitTest() error: %v", err)
	}

	// Simulate DNS rebinding to metadata IP right before execution.
	resolver.ips["rebind.example.com"] = []net.IPAddr{{IP: net.ParseIP("169.254.169.254")}}

	executorCalled := false
	w := NewWorker(repo, cfgSvc, validator, stubExecutor{
		fn: func(_ context.Context, _ k6runner.ExecutionSpec) k6runner.RunResult {
			executorCalled = true
			return k6runner.RunResult{}
		},
	}, limits, 50*time.Millisecond, nil)

	if _, err := w.ProcessNext(context.Background()); err != nil {
		t.Fatalf("ProcessNext() error: %v", err)
	}
	if executorCalled {
		t.Fatal("executor must not run when DNS rebinding is detected")
	}
	failedJob, _ := repo.GetByID(context.Background(), jobRebind.ID)
	if failedJob.Status != models.JobStatusFailed {
		t.Fatalf("status = %q, want FAILED", failedJob.Status)
	}

	// Test timeout & cancellation
	resolver.ips["rebind.example.com"] = []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}
	jobTimeout, _ := jobSvc.SubmitTest(context.Background(), userID, models.SubmitTestRequest{
		URL: "https://rebind.example.com/slow", Method: "GET", VirtualUsers: 2, DurationSeconds: 5, TimeoutSeconds: 2,
	})

	wTimeout := NewWorker(repo, cfgSvc, validator, stubExecutor{
		fn: func(_ context.Context, _ k6runner.ExecutionSpec) k6runner.RunResult {
			return k6runner.RunResult{TimedOut: true, ExitCode: -1, Err: context.DeadlineExceeded}
		},
	}, limits, 50*time.Millisecond, nil)
	_, _ = wTimeout.ProcessNext(context.Background())

	timedOutJob, _ := repo.GetByID(context.Background(), jobTimeout.ID)
	if timedOutJob.Status != models.JobStatusTimedOut {
		t.Fatalf("status = %q, want TIMED_OUT", timedOutJob.Status)
	}

	// Test live cancellation via worker.CancelRunningJob
	jobCancel, _ := jobSvc.SubmitTest(context.Background(), userID, models.SubmitTestRequest{
		URL: "https://rebind.example.com/cancel", Method: "GET", VirtualUsers: 2, DurationSeconds: 5, TimeoutSeconds: 2,
	})
	started := make(chan struct{})
	wCancel := NewWorker(repo, cfgSvc, validator, stubExecutor{
		fn: func(ctx context.Context, _ k6runner.ExecutionSpec) k6runner.RunResult {
			close(started)
			<-ctx.Done()
			return k6runner.RunResult{Cancelled: true, ExitCode: -1, Err: context.Canceled}
		},
	}, limits, 20*time.Millisecond, nil)
	jobSvc.SetExecutionHooks(wCancel)

	runCtx, stopWorker := context.WithCancel(context.Background())
	defer stopWorker()
	go wCancel.Start(runCtx)

	<-started
	if _, err := jobSvc.StopJob(context.Background(), userID, jobCancel.ID); err != nil {
		t.Fatalf("StopJob() error: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		j, _ := repo.GetByID(context.Background(), jobCancel.ID)
		if j.Status == models.JobStatusCancelled && j.ExitCode != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("cancelled job did not persist final state in time")
}

func TestWorkerEndToEndWithPostgresAndRealK6(t *testing.T) {
	if os.Getenv("PERTAAS_K6_INTEGRATION") != "1" {
		t.Skip("set PERTAAS_K6_INTEGRATION=1 to run end-to-end PostgreSQL + k6 worker test")
	}

	_ = config.LoadDotEnv("../../.env", ".env")
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load() error: %v", err)
	}

	db, err := database.OpenPool(cfg.DB)
	if err != nil {
		t.Fatalf("database.OpenPool() error: %v", err)
	}
	defer db.Close()

	ctx := context.Background()
	if err := db.Ping(ctx); err != nil {
		t.Fatalf("db.Ping() error: %v", err)
	}

	var hits atomic.Int64
	var baseURL string
	var getHits func() int64

	if _, lookErr := exec.LookPath("k6"); runtime.GOOS != "windows" || lookErr == nil {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		}))
		defer srv.Close()
		baseURL = srv.URL
		getHits = hits.Load
	} else {
		dir := t.TempDir()
		portFile := filepath.Join(dir, "port.txt")
		hitsFile := filepath.Join(dir, "hits.txt")
		toWSL := func(p string) string {
			abs, _ := filepath.Abs(p)
			vol := filepath.VolumeName(abs)
			return "/mnt/" + strings.ToLower(string(vol[0])) + filepath.ToSlash(abs[len(vol):])
		}
		pyScript := fmt.Sprintf(`
import http.server, socketserver, threading
PORT_PATH = %q
HITS_PATH = %q
LOCK = threading.Lock()
class Handler(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        with LOCK:
            with open(HITS_PATH, "a") as f:
                f.write("1\n")
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b'{"ok":true}')
    def log_message(self, format, *args):
        pass
class ThreadedServer(socketserver.ThreadingMixIn, http.server.HTTPServer):
    daemon_threads = True
srv = ThreadedServer(("127.0.0.1", 0), Handler)
with open(PORT_PATH, "w") as pf:
    pf.write(str(srv.server_port))
srv.serve_forever()
`, toWSL(portFile), toWSL(hitsFile))
		cmd := exec.Command("wsl.exe", "--exec", "python3", "-c", pyScript)
		if err := cmd.Start(); err != nil {
			t.Fatalf("start controlled WSL test HTTP server: %v", err)
		}
		defer func() {
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			_, _ = cmd.Process.Wait()
		}()
		var port string
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			if raw, readErr := os.ReadFile(portFile); readErr == nil && strings.TrimSpace(string(raw)) != "" {
				port = strings.TrimSpace(string(raw))
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if port == "" {
			t.Fatal("WSL test HTTP server did not start in time")
		}
		baseURL = "http://127.0.0.1:" + port
		getHits = func() int64 {
			raw, readErr := os.ReadFile(hitsFile)
			if readErr != nil {
				return 0
			}
			return int64(strings.Count(string(raw), "\n"))
		}
	}

	userRepo := repository.NewPostgresUserRepository(db.SQL())
	jobRepo := repository.NewPostgresTestJobRepository(db.SQL())

	userID := uuid.NewString()
	email := "k6-worker-" + userID[:8] + "@example.com"
	if _, err := userRepo.Create(ctx, models.User{
		ID:           userID,
		Name:         "K6 Worker Tester",
		Email:        email,
		PasswordHash: "hash",
	}); err != nil {
		t.Fatalf("create test user: %v", err)
	}
	defer func() {
		_, _ = db.SQL().ExecContext(ctx, `DELETE FROM users WHERE id = $1`, userID)
	}()

	// Seed a QUEUED job directly targeting the controlled local test HTTP server.
	secretsJSON, _ := json.Marshal(service.ProtectedSecrets{
		Auth: models.TestAuthInput{Type: "bearer", Token: "pg-k6-secret"},
	})
	cipher, err := security.NewSecretCipher(cfg.TestLimits.EncryptionKey)
	if err != nil {
		t.Fatalf("NewSecretCipher() error: %v", err)
	}
	enc, err := cipher.Encrypt(secretsJSON)
	if err != nil {
		t.Fatalf("Encrypt() error: %v", err)
	}

	jobID := uuid.NewString()
	if _, err := jobRepo.Enqueue(ctx, models.TestJob{
		ID:     jobID,
		UserID: userID,
		Configuration: models.TestJobConfigSnapshot{
			Name:            "E2E K6 Job",
			URL:             baseURL + "/ping",
			Method:          "GET",
			VirtualUsers:    2,
			DurationSeconds: 2,
			TimeoutSeconds:  5,
			Headers:         map[string]string{},
			Auth:            models.TestAuthPreview{Type: "bearer", HasSecret: true, SecretMasked: "********"},
		},
		EncryptedSecrets: enc,
	}, cfg.TestLimits.MaxActiveJobsPerUser); err != nil {
		t.Fatalf("Enqueue() error: %v", err)
	}

	claimed, err := jobRepo.ClaimNextJob(ctx, cfg.TestLimits.MaxConcurrentJobsGlobal, cfg.TestLimits.MaxConcurrentJobsPerUser)
	if err != nil {
		t.Fatalf("ClaimNextJob() error: %v", err)
	}
	if claimed.ID != jobID || claimed.Status != models.JobStatusRunning {
		t.Fatalf("unexpected claimed job: %+v", claimed)
	}

	cfgSvc := service.NewTestConfigService(nil, nil, cipher, cfg.TestLimits)
	secrets, err := cfgSvc.DecryptRawSecrets(claimed.EncryptedSecrets)
	if err != nil {
		t.Fatalf("DecryptRawSecrets() error: %v", err)
	}

	runner := k6runner.NewRunner(cfg.K6)
	res := runner.Run(ctx, buildExecutionSpec(claimed, secrets))
	if res.Err != nil || res.ExitCode != 0 {
		t.Fatalf("k6 Run() failed: exit=%d err=%v stderr=%s", res.ExitCode, res.Err, res.Stderr)
	}

	exitCode := res.ExitCode
	saved, err := jobRepo.SaveExecutionResult(ctx, claimed.ID, models.JobStatusCompleted, res.Stdout, res.Stderr, &exitCode, "")
	if err != nil {
		t.Fatalf("SaveExecutionResult() error: %v", err)
	}
	observedHits := getHits()
	if saved.Status != models.JobStatusCompleted || observedHits == 0 || !strings.Contains(saved.Stdout, "http_reqs") || !strings.Contains(saved.Stdout, "checks_succeeded...: 100.00%") {
		t.Fatalf("unexpected saved result: status=%s hits=%d stdout=\n%s", saved.Status, observedHits, saved.Stdout)
	}

	resultRepo := repository.NewPostgresTestResultRepository(db.SQL())
	w := NewWorker(jobRepo, cfgSvc, nil, runner, cfg.TestLimits, time.Second, nil)
	w.SetResultRepository(resultRepo)
	w.persistParsedMetrics(ctx, saved, res)
	// Calling persistParsedMetrics a second time must not insert a duplicate result.
	w.persistParsedMetrics(ctx, saved, res)

	resultSvc := service.NewTestResultService(jobRepo, resultRepo)
	gotResp, err := resultSvc.GetResultsByJob(ctx, userID, claimed.ID)
	if err != nil {
		t.Fatalf("GetResultsByJob() error: %v", err)
	}
	r := gotResp.Results
	if !gotResp.ExecutionSucceeded || !gotResp.ThresholdsPassed {
		t.Fatalf("expected execution_succeeded and thresholds_passed, got %+v", gotResp)
	}
	if r.TotalRequests != observedHits || r.SuccessfulRequests != observedHits || r.FailedRequests != 0 {
		t.Fatalf("saved request counts (%+v) do not match controlled server hits (%d)", r, observedHits)
	}
	stdoutMetrics, parseErr := k6runner.ParseMetrics(nil, saved.Stdout, 0)
	if parseErr != nil {
		t.Fatalf("ParseMetrics(stdout) error: %v", parseErr)
	}
	if r.TotalRequests != stdoutMetrics.TotalRequests || r.TotalIterations != stdoutMetrics.TotalIterations {
		t.Fatalf("saved metrics (%+v) do not match k6 stdout metrics (%+v)", r, stdoutMetrics)
	}
	if r.TotalIterations != observedHits || r.ActualVirtualUsers != 2 || r.RequestsPerSecond <= 0 {
		t.Fatalf("unexpected throughput/iterations/VUs in saved metrics: %+v", r)
	}
	if r.AverageLatency <= 0 || r.MaxLatency < r.MinLatency || r.P95Latency < r.P90Latency || r.P99Latency < r.P95Latency {
		t.Fatalf("unexpected latency percentiles in saved metrics: %+v", r)
	}
	if r.TestStartedAt.IsZero() || r.TestEndedAt.Before(r.TestStartedAt) {
		t.Fatalf("invalid test start/end timestamps: start=%v end=%v", r.TestStartedAt, r.TestEndedAt)
	}
}
