package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
	"github.com/kkxrthik/perfor_sas/backend/internal/database"
	"github.com/kkxrthik/perfor_sas/backend/internal/handlers"
	"github.com/kkxrthik/perfor_sas/backend/internal/k6runner"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
	"github.com/kkxrthik/perfor_sas/backend/internal/routes"
	"github.com/kkxrthik/perfor_sas/backend/internal/security"
	"github.com/kkxrthik/perfor_sas/backend/internal/service"
)

const workerControlledServerSource = `package main

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"
)

type statsSnapshot struct {
	TotalHits  int64            ` + "`json:\"total_hits\"`" + `
	ByPath     map[string]int64 ` + "`json:\"by_path\"`" + `
	AuthByPath map[string]string ` + "`json:\"auth_by_path\"`" + `
	BodyByPath map[string]string ` + "`json:\"body_by_path\"`" + `
}

func main() {
	var mu sync.Mutex
	var total int64
	byPath := make(map[string]int64)
	authByPath := make(map[string]string)
	bodyByPath := make(map[string]string)

	mux := http.NewServeMux()
	mux.HandleFunc("/__stats", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		cp := make(map[string]int64, len(byPath))
		for k, v := range byPath {
			cp[k] = v
		}
		ac := make(map[string]string, len(authByPath))
		for k, v := range authByPath {
			ac[k] = v
		}
		bc := make(map[string]string, len(bodyByPath))
		for k, v := range bodyByPath {
			bc[k] = v
		}
		snap := statsSnapshot{
			TotalHits:  total,
			ByPath:     cp,
			AuthByPath: ac,
			BodyByPath: bc,
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(snap)
	})

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if delayStr := r.URL.Query().Get("delay_ms"); delayStr != "" {
			if ms, err := strconv.Atoi(delayStr); err == nil && ms > 0 {
				timer := time.NewTimer(time.Duration(ms) * time.Millisecond)
				select {
				case <-timer.C:
				case <-r.Context().Done():
					timer.Stop()
					return
				}
			}
		}

		mu.Lock()
		total++
		byPath[r.URL.Path]++
		if a := r.Header.Get("Authorization"); a != "" {
			authByPath[r.URL.Path] = a
		}
		if len(bodyBytes) > 0 {
			bodyByPath[r.URL.Path] = string(bodyBytes)
		}
		mu.Unlock()

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(` + "`" + `{"ok":true}` + "`" + `))
	})

	log.Fatal(http.ListenAndServe(":8080", mux))
}
`

type workerControlledStats struct {
	TotalHits  int64             `json:"total_hits"`
	ByPath     map[string]int64  `json:"by_path"`
	AuthByPath map[string]string `json:"auth_by_path"`
	BodyByPath map[string]string `json:"body_by_path"`
}

func startWorkerControlledHTTPServer(t *testing.T) (containerIP string, getStats func() workerControlledStats) {
	t.Helper()

	archOut, err := exec.Command("docker", "version", "--format", "{{.Server.Arch}}").CombinedOutput()
	if err != nil {
		t.Fatalf("docker daemon not accessible: %v (%s)", err, strings.TrimSpace(string(archOut)))
	}
	goarch := strings.TrimSpace(string(archOut))
	if goarch == "x86_64" || goarch == "" {
		goarch = "amd64"
	} else if goarch == "aarch64" {
		goarch = "arm64"
	}

	buildDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(buildDir, "go.mod"), []byte("module controlledsrv\n\ngo 1.22\n"), 0o600); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	if err := os.WriteFile(filepath.Join(buildDir, "main.go"), []byte(workerControlledServerSource), 0o600); err != nil {
		t.Fatalf("write main.go: %v", err)
	}
	binDir := filepath.Join(buildDir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir binDir: %v", err)
	}
	buildCmd := exec.Command("go", "build", "-o", filepath.Join(binDir, "server"), ".")
	buildCmd.Dir = buildDir
	buildCmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+goarch, "CGO_ENABLED=0")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build controlled server failed: %v\n%s", err, string(out))
	}

	srvName := fmt.Sprintf("pertaas-worker-http-%d", time.Now().UnixNano())
	if out, err := exec.Command(
		"docker", "run", "-d", "--rm",
		"--name", srvName,
		"--network", "bridge",
		"-p", "127.0.0.1:0:8080",
		"--mount", "type=bind,src="+binDir+",dst=/app,readonly",
		"alpine:latest", "/app/server",
	).CombinedOutput(); err != nil {
		t.Fatalf("start controlled HTTP container failed: %v\n%s", err, string(out))
	}
	t.Cleanup(func() {
		_ = exec.Command("docker", "rm", "-f", srvName).Run()
	})

	ipOut, err := exec.Command("docker", "inspect", "-f", "{{.NetworkSettings.Networks.bridge.IPAddress}}", srvName).CombinedOutput()
	if err != nil {
		t.Fatalf("inspect controlled server IP failed: %v\n%s", err, string(ipOut))
	}
	containerIP = strings.TrimSpace(string(ipOut))
	if containerIP == "" {
		t.Fatal("controlled server container IP was empty")
	}

	portOut, err := exec.Command("docker", "port", srvName, "8080/tcp").CombinedOutput()
	if err != nil {
		t.Fatalf("query controlled server mapped port failed: %v\n%s", err, string(portOut))
	}
	hostAddr := strings.TrimSpace(strings.Split(strings.TrimSpace(string(portOut)), "\n")[0])
	statsURL := "http://" + hostAddr + "/__stats"

	client := &http.Client{Timeout: 2 * time.Second}
	var ready bool
	for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); {
		resp, reqErr := client.Get(statsURL)
		if reqErr == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				ready = true
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("controlled HTTP server not ready at %s", statsURL)
	}

	return containerIP, func() workerControlledStats {
		resp, err := client.Get(statsURL)
		if err != nil {
			t.Fatalf("GET %s failed: %v", statsURL, err)
		}
		defer resp.Body.Close()
		var s workerControlledStats
		if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
			t.Fatalf("decode stats JSON: %v", err)
		}
		return s
	}
}

type controlledTestTargetValidator struct {
	allowedHost string
	pinnedIP    netip.Addr
	fallback    *security.URLValidator
}

func (v controlledTestTargetValidator) ValidateTarget(ctx context.Context, rawURL string) (string, []netip.Addr, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err == nil && strings.EqualFold(parsed.Hostname(), v.allowedHost) {
		return parsed.String(), []netip.Addr{v.pinnedIP}, nil
	}
	return v.fallback.ValidateTarget(ctx, rawURL)
}

func (v controlledTestTargetValidator) RevalidateForExecution(ctx context.Context, rawURL string) ([]netip.Addr, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err == nil && strings.EqualFold(parsed.Hostname(), v.allowedHost) {
		return []netip.Addr{v.pinnedIP}, nil
	}
	return v.fallback.RevalidateForExecution(ctx, rawURL)
}

type shortDeadlineDockerExecutor struct {
	inner *k6runner.DockerRunner
	limit time.Duration
}

func (e shortDeadlineDockerExecutor) Run(ctx context.Context, spec k6runner.ExecutionSpec) k6runner.RunResult {
	dCtx, cancel := context.WithTimeout(ctx, e.limit)
	defer cancel()
	return e.inner.Run(dCtx, spec)
}

func listContainersByJobIDs(jobIDs ...string) ([]string, error) {
	var all []string
	for _, jobID := range jobIDs {
		out, err := exec.Command("docker", "ps", "-a", "--filter", "label=pertaas.job_id="+jobID, "--format", "{{.Names}}\t{{.State}}").CombinedOutput()
		if err != nil {
			return nil, fmt.Errorf("docker ps failed: %w (%s)", err, string(out))
		}
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			if trimmed := strings.TrimSpace(line); trimmed != "" {
				all = append(all, trimmed)
			}
		}
	}
	return all, nil
}

func TestWorkerDockerFullLifecycleAndHardening(t *testing.T) {
	if os.Getenv("PERTAAS_DOCKER_INTEGRATION") != "1" {
		t.Skip("set PERTAAS_DOCKER_INTEGRATION=1 to run full PostgreSQL + API + Worker + Docker lifecycle tests")
	}

	_ = config.LoadDotEnv("../../.env", ".env")
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load() error: %v", err)
	}
	cfg.K6.ExecutionMode = "docker"
	if cfg.K6.WorkerImage == "" {
		cfg.K6.WorkerImage = "pertaas-k6-worker:local"
	}
	if cfg.K6.WorkerNetwork == "" {
		cfg.K6.WorkerNetwork = "bridge"
	}
	if cfg.K6.WorkerCPUs == "" {
		cfg.K6.WorkerCPUs = "1.0"
	}
	if cfg.K6.WorkerMemory == "" {
		cfg.K6.WorkerMemory = "512m"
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

	serverIPStr, getStats := startWorkerControlledHTTPServer(t)
	pinnedIP, err := netip.ParseAddr(serverIPStr)
	if err != nil {
		t.Fatalf("parse server IP %q: %v", serverIPStr, err)
	}

	validator := controlledTestTargetValidator{
		allowedHost: "controlled-target.test",
		pinnedIP:    pinnedIP,
		fallback:    security.NewURLValidator(),
	}

	userRepo := repository.NewPostgresUserRepository(db.SQL())
	appRepo := repository.NewPostgresApplicationRepository(db.SQL())
	cfgRepo := repository.NewPostgresTestConfigRepository(db.SQL())
	jobRepo := repository.NewPostgresTestJobRepository(db.SQL())
	resRepo := repository.NewPostgresTestResultRepository(db.SQL())

	cipher, err := security.NewSecretCipher(cfg.TestLimits.EncryptionKey)
	if err != nil {
		t.Fatalf("NewSecretCipher() error: %v", err)
	}

	authSvc, err := service.NewAuthService(userRepo, cfg.Auth)
	if err != nil {
		t.Fatalf("NewAuthService() error: %v", err)
	}
	testConfigSvc := service.NewTestConfigService(cfgRepo, validator, cipher, cfg.TestLimits)
	testJobSvc := service.NewTestJobService(jobRepo, appRepo, testConfigSvc, cfg.TestLimits)
	testResultSvc := service.NewTestResultService(jobRepo, resRepo)

	dockerRunner := k6runner.NewDockerRunner(cfg.K6)
	limits := cfg.TestLimits
	if limits.MaxConcurrentJobsGlobal < 4 {
		limits.MaxConcurrentJobsGlobal = 4
	}
	if limits.MaxConcurrentJobsPerUser < 2 {
		limits.MaxConcurrentJobsPerUser = 2
	}
	execWorker := NewWorker(jobRepo, testConfigSvc, validator, dockerRunner, limits, 50*time.Millisecond, nil)
	execWorker.SetResultRepository(resRepo)
	testJobSvc.SetExecutionHooks(execWorker)

	router := routes.NewRouterWithDeps(routes.RouterDeps{
		Auth:          handlers.NewAuthHandler(authSvc),
		TestConfigs:   handlers.NewTestConfigHandler(testConfigSvc),
		TestJobs:      handlers.NewTestJobHandler(testJobSvc),
		TestResults:   handlers.NewTestResultHandler(testResultSvc),
		Authenticator: authSvc,
	}, cfg, nil)

	apiSrv := httptest.NewServer(router)
	defer apiSrv.Close()

	registerAndLogin := func(name string) (userID, token string) {
		email := "docker-e2e-" + uuid.NewString()[:8] + "@example.com"
		payload, _ := json.Marshal(map[string]string{
			"name":     name,
			"email":    email,
			"password": "Password123!",
		})
		resp, err := http.Post(apiSrv.URL+"/api/auth/register", "application/json", bytes.NewReader(payload))
		if err != nil {
			t.Fatalf("POST /api/auth/register error: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("register status = %d", resp.StatusCode)
		}
		var body struct {
			Token string      `json:"token"`
			User  models.User `json:"user"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("decode register response: %v", err)
		}
		t.Cleanup(func() {
			_, _ = db.SQL().ExecContext(context.Background(), `DELETE FROM users WHERE id = $1`, body.User.ID)
		})
		return body.User.ID, body.Token
	}

	apiRequest := func(method, path, token string, reqBody any) (int, []byte) {
		var rBody *bytes.Reader
		if reqBody != nil {
			raw, _ := json.Marshal(reqBody)
			rBody = bytes.NewReader(raw)
		} else {
			rBody = bytes.NewReader(nil)
		}
		req, err := http.NewRequest(method, apiSrv.URL+path, rBody)
		if err != nil {
			t.Fatalf("NewRequest error: %v", err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s error: %v", method, path, err)
		}
		defer resp.Body.Close()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(resp.Body)
		return resp.StatusCode, buf.Bytes()
	}

	waitJobStatus := func(token, jobID string, wantStatuses ...models.JobStatus) models.TestJob {
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			status, raw := apiRequest(http.MethodGet, "/api/tests/"+jobID, token, nil)
			if status == http.StatusOK {
				var env struct {
					Job models.TestJob `json:"job"`
				}
				if json.Unmarshal(raw, &env) == nil {
					for _, w := range wantStatuses {
						if env.Job.Status == w {
							return env.Job
						}
					}
				}
			}
			time.Sleep(100 * time.Millisecond)
		}
		_, raw := apiRequest(http.MethodGet, "/api/tests/"+jobID, token, nil)
		t.Fatalf("job %s did not reach %v in time; last payload: %s", jobID, wantStatuses, string(raw))
		return models.TestJob{}
	}

	t.Run("end-to-end API queue worker Docker execution and persistence", func(t *testing.T) {
		_, token := registerAndLogin("Docker E2E User")
		const secretToken = "e2e-api-secret-bearer-123"
		const secretBody = `{"payload":"e2e-body-secret-456"}`

		code, raw := apiRequest(http.MethodPost, "/api/tests", token, models.SubmitTestRequest{
			Name:            "Docker E2E Test",
			URL:             "http://controlled-target.test:8080/e2e",
			Method:          "POST",
			VirtualUsers:    2,
			DurationSeconds: 2,
			TimeoutSeconds:  5,
			Headers:         map[string]string{"Content-Type": "application/json"},
			Auth:            &models.TestAuthInput{Type: "bearer", Token: secretToken},
			Body:            secretBody,
		})
		if code != http.StatusCreated {
			t.Fatalf("POST /api/tests status = %d body=%s", code, string(raw))
		}
		var submitEnv struct {
			Job models.TestJob `json:"job"`
		}
		if err := json.Unmarshal(raw, &submitEnv); err != nil {
			t.Fatalf("unmarshal submit response: %v", err)
		}
		if submitEnv.Job.Status != models.JobStatusQueued {
			t.Fatalf("initial status = %s, want QUEUED", submitEnv.Job.Status)
		}
		if strings.Contains(string(raw), secretToken) {
			t.Fatalf("POST /api/tests response exposed secret bearer token: %s", string(raw))
		}

		workerCtx, stopWorker := context.WithCancel(context.Background())
		workerDone := make(chan struct{})
		go func() {
			execWorker.Start(workerCtx)
			close(workerDone)
		}()
		defer func() {
			stopWorker()
			<-workerDone
		}()

		completed := waitJobStatus(token, submitEnv.Job.ID, models.JobStatusCompleted, models.JobStatusFailed)
		if completed.Status != models.JobStatusCompleted {
			t.Fatalf("job failed unexpectedly: status=%s err=%s stderr=%s", completed.Status, completed.ErrorMessage, completed.Stderr)
		}
		if completed.StartedAt == nil || completed.CompletedAt == nil {
			t.Fatalf("expected job timestamps to be populated: %+v", completed)
		}
		if strings.Contains(completed.Stdout, secretToken) || strings.Contains(completed.Stderr, secretToken) || strings.Contains(completed.Stdout, secretBody) {
			t.Fatalf("job output leaked secret credentials or body")
		}

		resCode, resRaw := apiRequest(http.MethodGet, "/api/tests/"+submitEnv.Job.ID+"/results", token, nil)
		if resCode != http.StatusOK {
			t.Fatalf("GET /api/tests/{id}/results status = %d body=%s", resCode, string(resRaw))
		}
		var resEnv service.TestResultResponse
		if err := json.Unmarshal(resRaw, &resEnv); err != nil {
			t.Fatalf("unmarshal test results response: %v", err)
		}

		stats := getStats()
		if stats.ByPath["/e2e"] == 0 || resEnv.Results.TotalRequests != stats.ByPath["/e2e"] {
			t.Fatalf("persisted total_requests=%d != controlled server /e2e hits=%d", resEnv.Results.TotalRequests, stats.ByPath["/e2e"])
		}
		if stats.AuthByPath["/e2e"] != "Bearer "+secretToken || stats.BodyByPath["/e2e"] != secretBody {
			t.Fatalf("controlled server did not receive expected POST auth/body: %+v", stats)
		}
		if !resEnv.ExecutionSucceeded || !resEnv.ThresholdsPassed {
			t.Fatalf("expected execution_succeeded and thresholds_passed, got %+v", resEnv)
		}
		if resEnv.Results.ActualVirtualUsers != 2 || resEnv.Results.RequestsPerSecond <= 0 || resEnv.Results.AverageLatency <= 0 {
			t.Fatalf("unexpected persisted metrics: %+v", resEnv.Results)
		}

		leftovers, err := listContainersByJobIDs(submitEnv.Job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(leftovers) != 0 {
			t.Fatalf("expected 0 leftover worker containers, found %v", leftovers)
		}
	})

	t.Run("concurrent execution isolates two Docker worker containers and PostgreSQL results", func(t *testing.T) {
		_, tokenA := registerAndLogin("Concurrent User A")
		_, tokenB := registerAndLogin("Concurrent User B")

		submitJob := func(tok, path, secret string) string {
			code, raw := apiRequest(http.MethodPost, "/api/tests", tok, models.SubmitTestRequest{
				Name:            "Concurrent " + path,
				URL:             "http://controlled-target.test:8080" + path,
				Method:          "GET",
				VirtualUsers:    2,
				DurationSeconds: 4,
				TimeoutSeconds:  5,
				Auth:            &models.TestAuthInput{Type: "bearer", Token: secret},
			})
			if code != http.StatusCreated {
				t.Fatalf("submit %s status=%d body=%s", path, code, string(raw))
			}
			var env struct {
				Job models.TestJob `json:"job"`
			}
			_ = json.Unmarshal(raw, &env)
			return env.Job.ID
		}

		jobA := submitJob(tokenA, "/concurrent-a", "concurrent-token-alpha")
		jobB := submitJob(tokenB, "/concurrent-b", "concurrent-token-beta")

		workerCtx, stopWorker := context.WithCancel(context.Background())
		workerDone := make(chan struct{})
		go func() {
			execWorker.Start(workerCtx)
			close(workerDone)
		}()
		defer func() {
			stopWorker()
			<-workerDone
		}()

		// Confirm two separate Docker worker containers execute concurrently.
		var sawConcurrent bool
		for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); {
			containers, _ := listContainersByJobIDs(jobA, jobB)
			runningCount := 0
			for _, line := range containers {
				if strings.HasSuffix(line, "\trunning") {
					runningCount++
				}
			}
			if runningCount >= 2 {
				sawConcurrent = true
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if !sawConcurrent {
			t.Fatal("expected at least 2 Docker worker containers running concurrently")
		}

		doneA := waitJobStatus(tokenA, jobA, models.JobStatusCompleted, models.JobStatusFailed)
		doneB := waitJobStatus(tokenB, jobB, models.JobStatusCompleted, models.JobStatusFailed)
		if doneA.Status != models.JobStatusCompleted || doneB.Status != models.JobStatusCompleted {
			t.Fatalf("concurrent jobs did not both complete: A=%s (%s) B=%s (%s)", doneA.Status, doneA.ErrorMessage, doneB.Status, doneB.ErrorMessage)
		}

		var resA, resB service.TestResultResponse
		_, rawA := apiRequest(http.MethodGet, "/api/tests/"+jobA+"/results", tokenA, nil)
		_, rawB := apiRequest(http.MethodGet, "/api/tests/"+jobB+"/results", tokenB, nil)
		_ = json.Unmarshal(rawA, &resA)
		_ = json.Unmarshal(rawB, &resB)

		stats := getStats()
		if resA.Results.TotalRequests == 0 || resA.Results.TotalRequests != stats.ByPath["/concurrent-a"] {
			t.Fatalf("jobA total_requests=%d != /concurrent-a hits=%d", resA.Results.TotalRequests, stats.ByPath["/concurrent-a"])
		}
		if resB.Results.TotalRequests == 0 || resB.Results.TotalRequests != stats.ByPath["/concurrent-b"] {
			t.Fatalf("jobB total_requests=%d != /concurrent-b hits=%d", resB.Results.TotalRequests, stats.ByPath["/concurrent-b"])
		}
		if stats.AuthByPath["/concurrent-a"] != "Bearer concurrent-token-alpha" || stats.AuthByPath["/concurrent-b"] != "Bearer concurrent-token-beta" {
			t.Fatalf("concurrent jobs mixed auth headers: %+v", stats.AuthByPath)
		}

		leftovers, err := listContainersByJobIDs(jobA, jobB)
		if err != nil {
			t.Fatal(err)
		}
		if len(leftovers) != 0 {
			t.Fatalf("expected 0 leftover worker containers after concurrent run, found %v", leftovers)
		}
	})

	t.Run("stop API cancels running Docker container and removes it", func(t *testing.T) {
		_, token := registerAndLogin("Docker Cancel User")
		code, raw := apiRequest(http.MethodPost, "/api/tests", token, models.SubmitTestRequest{
			Name:            "Cancel Docker Test",
			URL:             "http://controlled-target.test:8080/cancel-check",
			Method:          "GET",
			VirtualUsers:    2,
			DurationSeconds: 15,
			TimeoutSeconds:  5,
		})
		if code != http.StatusCreated {
			t.Fatalf("submit cancel job status=%d body=%s", code, string(raw))
		}
		var submitEnv struct {
			Job models.TestJob `json:"job"`
		}
		_ = json.Unmarshal(raw, &submitEnv)

		workerCtx, stopWorker := context.WithCancel(context.Background())
		workerDone := make(chan struct{})
		go func() {
			execWorker.Start(workerCtx)
			close(workerDone)
		}()
		defer func() {
			stopWorker()
			<-workerDone
		}()

		waitJobStatus(token, submitEnv.Job.ID, models.JobStatusRunning)
		// Wait until the Docker container has actually started.
		var containerStarted bool
		for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); {
			containers, _ := listContainersByJobIDs(submitEnv.Job.ID)
			if len(containers) > 0 {
				containerStarted = true
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if !containerStarted {
			t.Fatal("expected running Docker container before calling /stop")
		}

		stopCode, stopRaw := apiRequest(http.MethodPost, "/api/tests/"+submitEnv.Job.ID+"/stop", token, nil)
		if stopCode != http.StatusOK {
			t.Fatalf("POST /api/tests/{id}/stop status=%d body=%s", stopCode, string(stopRaw))
		}

		cancelled := waitJobStatus(token, submitEnv.Job.ID, models.JobStatusCancelled)
		if cancelled.Status != models.JobStatusCancelled {
			t.Fatalf("expected CANCELLED, got %s", cancelled.Status)
		}

		// StopJob marks PostgreSQL CANCELLED before cancelling the active Docker worker goroutine,
		// so wait briefly for CancelRunningJob -> DockerRunner cleanup to force-remove the container.
		var containersRemoved bool
		for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); {
			leftovers, listErr := listContainersByJobIDs(submitEnv.Job.ID)
			if listErr != nil {
				t.Fatal(listErr)
			}
			if len(leftovers) == 0 {
				containersRemoved = true
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if !containersRemoved {
			leftovers, _ := listContainersByJobIDs(submitEnv.Job.ID)
			t.Fatalf("expected 0 orphaned containers after cancellation, found %v", leftovers)
		}
		finalJob := waitJobStatus(token, submitEnv.Job.ID, models.JobStatusCancelled)
		if finalJob.Status != models.JobStatusCancelled {
			t.Fatalf("expected status to remain CANCELLED, got %s", finalJob.Status)
		}
	})

	t.Run("execution timeout transitions PostgreSQL job to TIMED_OUT and removes container", func(t *testing.T) {
		_, token := registerAndLogin("Docker Timeout User")
		code, raw := apiRequest(http.MethodPost, "/api/tests", token, models.SubmitTestRequest{
			Name:            "Timeout Docker Test",
			URL:             "http://controlled-target.test:8080/slow?delay_ms=10000",
			Method:          "GET",
			VirtualUsers:    1,
			DurationSeconds: 15,
			TimeoutSeconds:  10,
		})
		if code != http.StatusCreated {
			t.Fatalf("submit timeout job status=%d body=%s", code, string(raw))
		}
		var submitEnv struct {
			Job models.TestJob `json:"job"`
		}
		_ = json.Unmarshal(raw, &submitEnv)

		timeoutWorker := NewWorker(
			jobRepo,
			testConfigSvc,
			validator,
			shortDeadlineDockerExecutor{inner: dockerRunner, limit: 2 * time.Second},
			limits,
			50*time.Millisecond,
			nil,
		)
		processed, procErr := timeoutWorker.ProcessNext(context.Background())
		if procErr != nil || !processed {
			t.Fatalf("ProcessNext() processed=%v err=%v", processed, procErr)
		}

		timedOut := waitJobStatus(token, submitEnv.Job.ID, models.JobStatusTimedOut)
		if timedOut.Status != models.JobStatusTimedOut {
			t.Fatalf("expected TIMED_OUT, got %s", timedOut.Status)
		}

		leftovers, err := listContainersByJobIDs(submitEnv.Job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(leftovers) != 0 {
			t.Fatalf("expected 0 orphaned containers after timeout, found %v", leftovers)
		}
	})

	t.Run("invalid container image marks PostgreSQL job FAILED safely", func(t *testing.T) {
		_, token := registerAndLogin("Docker Failure User")
		const secret = "docker-fail-secret-value"
		code, raw := apiRequest(http.MethodPost, "/api/tests", token, models.SubmitTestRequest{
			Name:            "Fail Docker Test",
			URL:             "http://controlled-target.test:8080/fail-image",
			Method:          "GET",
			VirtualUsers:    1,
			DurationSeconds: 1,
			TimeoutSeconds:  2,
			Auth:            &models.TestAuthInput{Type: "bearer", Token: secret},
		})
		if code != http.StatusCreated {
			t.Fatalf("submit fail job status=%d body=%s", code, string(raw))
		}
		var submitEnv struct {
			Job models.TestJob `json:"job"`
		}
		_ = json.Unmarshal(raw, &submitEnv)

		badCfg := cfg.K6
		badCfg.WorkerImage = "pertaas-nonexistent-worker:invalid"
		failWorker := NewWorker(jobRepo, testConfigSvc, validator, k6runner.NewDockerRunner(badCfg), limits, 50*time.Millisecond, nil)
		processed, procErr := failWorker.ProcessNext(context.Background())
		if procErr != nil || !processed {
			t.Fatalf("ProcessNext() processed=%v err=%v", processed, procErr)
		}

		failedJob := waitJobStatus(token, submitEnv.Job.ID, models.JobStatusFailed)
		if failedJob.Status != models.JobStatusFailed || failedJob.ErrorMessage == "" {
			t.Fatalf("expected FAILED with error message, got %+v", failedJob)
		}
		if strings.Contains(failedJob.ErrorMessage, secret) || strings.Contains(failedJob.Stderr, secret) || strings.Contains(failedJob.Stdout, secret) {
			t.Fatal("failed job diagnostics exposed secret")
		}
	})

	t.Run("graceful worker shutdown cancels active Docker job and removes container", func(t *testing.T) {
		_, token := registerAndLogin("Docker Shutdown User")
		code, raw := apiRequest(http.MethodPost, "/api/tests", token, models.SubmitTestRequest{
			Name:            "Shutdown Docker Test",
			URL:             "http://controlled-target.test:8080/shutdown-check",
			Method:          "GET",
			VirtualUsers:    2,
			DurationSeconds: 15,
			TimeoutSeconds:  5,
		})
		if code != http.StatusCreated {
			t.Fatalf("submit shutdown job status=%d body=%s", code, string(raw))
		}
		var submitEnv struct {
			Job models.TestJob `json:"job"`
		}
		_ = json.Unmarshal(raw, &submitEnv)

		workerCtx, stopWorker := context.WithCancel(context.Background())
		workerDone := make(chan struct{})
		go func() {
			execWorker.Start(workerCtx)
			close(workerDone)
		}()

		waitJobStatus(token, submitEnv.Job.ID, models.JobStatusRunning)
		for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); {
			containers, _ := listContainersByJobIDs(submitEnv.Job.ID)
			if len(containers) > 0 {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}

		stopWorker()
		select {
		case <-workerDone:
		case <-time.After(15 * time.Second):
			t.Fatal("worker did not stop gracefully in time")
		}

		cancelled := waitJobStatus(token, submitEnv.Job.ID, models.JobStatusCancelled)
		if cancelled.Status != models.JobStatusCancelled {
			t.Fatalf("expected CANCELLED on graceful worker shutdown, got %s", cancelled.Status)
		}
		leftovers, err := listContainersByJobIDs(submitEnv.Job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(leftovers) != 0 {
			t.Fatalf("expected 0 orphaned containers after worker shutdown, found %v", leftovers)
		}
	})
}
