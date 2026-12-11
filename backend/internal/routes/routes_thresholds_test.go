package routes

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
	"github.com/kkxrthik/perfor_sas/backend/internal/handlers"
	"github.com/kkxrthik/perfor_sas/backend/internal/k6runner"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
	"github.com/kkxrthik/perfor_sas/backend/internal/security"
	"github.com/kkxrthik/perfor_sas/backend/internal/service"
	"github.com/kkxrthik/perfor_sas/backend/internal/worker"
)

type memJobRepoRoutes struct {
	mu   sync.Mutex
	jobs map[string]models.TestJob
	seq  []string
}

func newMemJobRepoRoutes() *memJobRepoRoutes {
	return &memJobRepoRoutes{jobs: make(map[string]models.TestJob)}
}

func (m *memJobRepoRoutes) Enqueue(_ context.Context, job models.TestJob, _ int) (models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	job.Status = models.JobStatusQueued
	job.CreatedAt = time.Now().UTC()
	m.jobs[job.ID] = job
	m.seq = append(m.seq, job.ID)
	return job, nil
}

func (m *memJobRepoRoutes) ListByUser(_ context.Context, userID string) ([]models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]models.TestJob, 0)
	for _, j := range m.jobs {
		if j.UserID == userID {
			out = append(out, j)
		}
	}
	return out, nil
}

func (m *memJobRepoRoutes) GetByID(_ context.Context, id string) (models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	if !ok {
		return models.TestJob{}, repository.ErrTestJobNotFound
	}
	return j, nil
}

func (m *memJobRepoRoutes) ClaimNextJob(_ context.Context, _, _ int) (models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range m.seq {
		j := m.jobs[id]
		if j.Status == models.JobStatusQueued {
			now := time.Now().UTC()
			j.Status = models.JobStatusRunning
			j.StartedAt = &now
			m.jobs[id] = j
			return j, nil
		}
	}
	return models.TestJob{}, repository.ErrNoQueuedJobs
}

func (m *memJobRepoRoutes) CancelByOwner(_ context.Context, jobID, userID string) (models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[jobID]
	if !ok {
		return models.TestJob{}, repository.ErrTestJobNotFound
	}
	if j.UserID != userID {
		return models.TestJob{}, repository.ErrJobForbidden
	}
	j.Status = models.JobStatusCancelled
	now := time.Now().UTC()
	j.CompletedAt = &now
	m.jobs[jobID] = j
	return j, nil
}

func (m *memJobRepoRoutes) TransitionStatus(_ context.Context, jobID string, _, to models.JobStatus, errMsg string) (models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[jobID]
	if !ok {
		return models.TestJob{}, repository.ErrTestJobNotFound
	}
	j.Status = to
	j.ErrorMessage = errMsg
	m.jobs[jobID] = j
	return j, nil
}

func (m *memJobRepoRoutes) SaveExecutionResult(_ context.Context, jobID string, to models.JobStatus, stdout, stderr string, exitCode *int, errMsg string) (models.TestJob, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[jobID]
	if !ok {
		return models.TestJob{}, repository.ErrTestJobNotFound
	}
	j.Status = to
	j.Stdout = stdout
	j.Stderr = stderr
	j.ExitCode = exitCode
	j.ErrorMessage = errMsg
	now := time.Now().UTC()
	j.CompletedAt = &now
	m.jobs[jobID] = j
	return j, nil
}

type memResultRepoRoutes struct {
	mu      sync.Mutex
	results map[string]models.TestResult
}

func newMemResultRepoRoutes() *memResultRepoRoutes {
	return &memResultRepoRoutes{results: make(map[string]models.TestResult)}
}

func (m *memResultRepoRoutes) CreateIfAbsent(_ context.Context, result models.TestResult) (models.TestResult, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, exists := m.results[result.JobID]; exists {
		return existing, false, nil
	}
	result.CreatedAt = time.Now().UTC()
	m.results[result.JobID] = result
	return result, true, nil
}

func (m *memResultRepoRoutes) GetByJobID(_ context.Context, jobID string) (models.TestResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.results[jobID]
	if !ok {
		return models.TestResult{}, repository.ErrTestResultNotFound
	}
	return r, nil
}

func (m *memResultRepoRoutes) GetDashboardSummary(_ context.Context, _ string) (repository.DashboardSummary, error) {
	return repository.DashboardSummary{RecentTests: []models.TestJob{}}, nil
}

type sequencedK6Executor struct {
	mu        sync.Mutex
	summaries [][]byte
	idx       int
}

func (s *sequencedK6Executor) Run(_ context.Context, _ k6runner.ExecutionSpec) k6runner.RunResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw := s.summaries[s.idx]
	s.idx++
	return k6runner.RunResult{
		SummaryJSON: raw,
		ExitCode:    0,
		StartedAt:   time.Now().Add(-2 * time.Second).UTC(),
		EndedAt:     time.Now().UTC(),
	}
}

func TestRouterThresholdsEvaluationAndComparisonFlow(t *testing.T) {
	logger := log.New(httptest.NewRecorder(), "", 0)
	healthSvc := service.NewHealthServiceWithDeps("pertaas-backend", stubDBPinger{}, nil)
	authSvc, err := service.NewAuthService(newInMemoryUserRepo(), config.AuthConfig{
		JWTSecret:  "0123456789abcdef0123456789abcdef",
		JWTExpiry:  time.Hour,
		JWTIssuer:  "pertaas-test",
		BcryptCost: bcrypt.MinCost,
	})
	if err != nil {
		t.Fatalf("NewAuthService() error: %v", err)
	}

	validator := security.NewURLValidatorWithResolver(&stubIPResolver{
		ips: map[string][]net.IPAddr{
			"api.example.com": {{IP: net.ParseIP("93.184.216.34")}},
		},
	}, time.Second)
	cipher, err := security.NewSecretCipher("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("NewSecretCipher() error: %v", err)
	}

	limits := config.TestLimitsConfig{
		MaxVirtualUsers:          50,
		MaxTestDurationSeconds:   120,
		MaxRequestTimeoutSeconds: 30,
		MaxRequestSizeBytes:      4096,
		MaxActiveJobsPerUser:     10,
		MaxConcurrentJobsGlobal:  5,
		MaxConcurrentJobsPerUser: 5,
	}
	tcSvc := service.NewTestConfigService(newInMemoryTestConfigRepo(), validator, cipher, limits)
	jobRepo := newMemJobRepoRoutes()
	resRepo := newMemResultRepoRoutes()
	appRepo := newInMemoryAppRepo()
	jobSvc := service.NewTestJobService(jobRepo, appRepo, tcSvc, limits)
	resSvc := service.NewTestResultService(jobRepo, resRepo)

	exec := &sequencedK6Executor{
		summaries: [][]byte{
			[]byte(`{"metrics":{"http_reqs":{"count":500,"rate":100},"iterations":{"count":500},"http_req_failed":{"passes":2,"fails":498,"value":0.004},"http_req_duration":{"avg":120,"min":20,"med":110,"max":390,"p(90)":210,"p(95)":280,"p(99)":410},"vus_max":{"max":10}}}`),
			[]byte(`{"metrics":{"http_reqs":{"count":200,"rate":40},"iterations":{"count":200},"http_req_failed":{"passes":6,"fails":194,"value":0.03},"http_req_duration":{"avg":260,"min":40,"med":240,"max":1200,"p(90)":480,"p(95)":610,"p(99)":1120},"vus_max":{"max":10}}}`),
		},
	}
	w := worker.NewWorker(jobRepo, tcSvc, validator, exec, limits, 50*time.Millisecond, logger)
	w.SetResultRepository(resRepo)

	router := NewRouterWithDeps(RouterDeps{
		Health:        handlers.NewHealthHandler(healthSvc),
		Ready:         handlers.NewReadyHandler(healthSvc),
		Auth:          handlers.NewAuthHandler(authSvc),
		TestConfigs:   handlers.NewTestConfigHandler(tcSvc),
		TestJobs:      handlers.NewTestJobHandler(jobSvc),
		TestResults:   handlers.NewTestResultHandler(resSvc),
		Authenticator: authSvc,
	}, config.Config{
		ServiceName:        "pertaas-backend",
		CORSAllowedOrigins: []string{"http://localhost:5173"},
	}, logger)

	reg := func(email string) string {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/auth/register", bytes.NewBufferString(`{"name":"Dev","email":"`+email+`","password":"Password123!"}`)))
		var authRes service.AuthResult
		_ = json.NewDecoder(rec.Body).Decode(&authRes)
		return authRes.Token
	}
	tokenA := reg("perf@example.com")
	tokenB := reg("other-perf@example.com")

	submitJob := func(name string) string {
		payload := `{"name":"` + name + `","url":"https://api.example.com/v1/orders","method":"GET","virtual_users":10,"duration_seconds":5,"timeout_seconds":5,"thresholds":{"p95_latency_ms":500,"p99_latency_ms":1000,"max_error_rate":1,"min_requests_per_second":50}}`
		req := httptest.NewRequest(http.MethodPost, "/api/tests", bytes.NewBufferString(payload))
		req.Header.Set("Authorization", "Bearer "+tokenA)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("submit %s status = %d: %s", name, rec.Code, rec.Body.String())
		}
		var body struct {
			Job models.TestJob `json:"job"`
		}
		_ = json.NewDecoder(rec.Body).Decode(&body)
		return body.Job.ID
	}

	baselineID := submitJob("Baseline Run")
	candidateID := submitJob("Candidate Run")

	for i := 0; i < 2; i++ {
		ok, err := w.ProcessNext(context.Background())
		if err != nil || !ok {
			t.Fatalf("ProcessNext(%d) ok=%v err=%v", i, ok, err)
		}
	}

	// Candidate execution succeeded (COMPLETED) even though its performance thresholds failed!
	candReq := httptest.NewRequest(http.MethodGet, "/api/tests/"+candidateID+"/results", nil)
	candReq.Header.Set("Authorization", "Bearer "+tokenA)
	candRec := httptest.NewRecorder()
	router.ServeHTTP(candRec, candReq)
	if candRec.Code != http.StatusOK {
		t.Fatalf("GET candidate results = %d: %s", candRec.Code, candRec.Body.String())
	}
	var candReport service.TestResultResponse
	if err := json.NewDecoder(candRec.Body).Decode(&candReport); err != nil {
		t.Fatalf("decode candidate report: %v", err)
	}
	if candReport.JobStatus != models.JobStatusCompleted || !candReport.ExecutionSucceeded {
		t.Fatalf("expected execution status COMPLETED preserved, got status=%s execOK=%v", candReport.JobStatus, candReport.ExecutionSucceeded)
	}
	if candReport.ThresholdsPassed {
		t.Fatalf("expected candidate thresholds_passed=false")
	}
	if candReport.ThresholdEvaluation == nil || candReport.ThresholdEvaluation.FailedCount != 4 {
		t.Fatalf("expected all 4 thresholds failed on candidate run, got %+v", candReport.ThresholdEvaluation)
	}

	// Historical comparison succeeds for owner and detects regressions.
	cmpReq := httptest.NewRequest(http.MethodGet, "/api/tests/compare?baseline="+baselineID+"&candidate="+candidateID, nil)
	cmpReq.Header.Set("Authorization", "Bearer "+tokenA)
	cmpRec := httptest.NewRecorder()
	router.ServeHTTP(cmpRec, cmpReq)
	if cmpRec.Code != http.StatusOK {
		t.Fatalf("GET /api/tests/compare = %d: %s", cmpRec.Code, cmpRec.Body.String())
	}
	var cmp service.TestComparisonResponse
	if err := json.NewDecoder(cmpRec.Body).Decode(&cmp); err != nil {
		t.Fatalf("decode comparison: %v", err)
	}
	if cmp.Assessment.OverallStatus != "possible_regression" {
		t.Fatalf("OverallStatus = %q, want possible_regression", cmp.Assessment.OverallStatus)
	}

	// Other user cannot compare owner's runs.
	forbReq := httptest.NewRequest(http.MethodGet, "/api/tests/compare?baseline="+baselineID+"&candidate="+candidateID, nil)
	forbReq.Header.Set("Authorization", "Bearer "+tokenB)
	forbRec := httptest.NewRecorder()
	router.ServeHTTP(forbRec, forbReq)
	if forbRec.Code != http.StatusForbidden {
		t.Fatalf("non-owner compare = %d, want 403", forbRec.Code)
	}
}
