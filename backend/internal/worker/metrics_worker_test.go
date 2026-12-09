package worker

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
	"github.com/kkxrthik/perfor_sas/backend/internal/k6runner"
	"github.com/kkxrthik/perfor_sas/backend/internal/metrics"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/security"
)

type stubMetricExecutor struct {
	results []k6runner.RunResult
	idx     int
}

func (s *stubMetricExecutor) Run(_ context.Context, _ k6runner.ExecutionSpec) k6runner.RunResult {
	res := s.results[s.idx]
	s.idx++
	return res
}

func TestWorkerMetricsSeparationAndFailureTracking(t *testing.T) {
	collector := metrics.NewCollector(nil)
	repo := newMemJobRepo()
	validator := security.NewURLValidatorWithResolver(&stubResolver{
		ips: map[string][]net.IPAddr{
			"api.example.com": {{IP: net.ParseIP("93.184.216.34")}},
		},
	}, time.Second)

	executor := &stubMetricExecutor{
		results: []k6runner.RunResult{
			// 1. Target app threshold failure (exit 99, completed run) -> NOT a worker failure!
			{ExitCode: 99, ThresholdsFailed: true, StartedAt: time.Now().Add(-time.Second), EndedAt: time.Now()},
			// 2. Worker timeout -> counts as worker failure reason="timeout".
			{ExitCode: -1, TimedOut: true, Err: context.DeadlineExceeded, StartedAt: time.Now().Add(-2 * time.Second), EndedAt: time.Now()},
			// 3. Worker execution error -> counts as worker failure reason="execution_error".
			{ExitCode: 1, Err: errors.New("container crash"), StartedAt: time.Now().Add(-time.Second), EndedAt: time.Now()},
		},
	}

	w := NewWorker(repo, nil, validator, executor, config.TestLimitsConfig{
		MaxConcurrentJobsGlobal:  2,
		MaxConcurrentJobsPerUser: 2,
	}, 50*time.Millisecond, log.New(httptest.NewRecorder(), "", 0))
	w.SetMetricsCollector(collector, "docker")

	for _, id := range []string{"job-thresh", "job-timeout", "job-fail"} {
		_, _ = repo.Enqueue(context.Background(), models.TestJob{
			ID:     id,
			UserID: "user-1",
			Configuration: models.TestJobConfigSnapshot{
				URL:             "https://api.example.com/health",
				Method:          http.MethodGet,
				VirtualUsers:    1,
				DurationSeconds: 1,
				TimeoutSeconds:  5,
			},
		}, 10)
		collector.RecordJobEnqueued()
	}

	for i := 0; i < 3; i++ {
		processed, err := w.ProcessNext(context.Background())
		if err != nil || !processed {
			t.Fatalf("ProcessNext(%d) processed=%v err=%v", i, processed, err)
		}
	}

	rec := httptest.NewRecorder()
	collector.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := rec.Body.String()

	for _, want := range []string{
		`pertaas_running_workers{execution_mode="docker"} 0`,
		`pertaas_queued_test_jobs 0`,
		`pertaas_active_test_jobs 0`,
		`pertaas_test_jobs_finished_total{execution_mode="docker",status="COMPLETED"} 1`,
		`pertaas_test_jobs_finished_total{execution_mode="docker",status="TIMED_OUT"} 1`,
		`pertaas_test_jobs_finished_total{execution_mode="docker",status="FAILED"} 1`,
		`pertaas_worker_failures_total{execution_mode="docker",reason="timeout"} 1`,
		`pertaas_worker_failures_total{execution_mode="docker",reason="execution_error"} 1`,
		`pertaas_job_execution_duration_seconds_count{execution_mode="docker",status="COMPLETED"} 1`,
		`pertaas_job_execution_duration_seconds_count{execution_mode="docker",status="TIMED_OUT"} 1`,
		`pertaas_job_execution_duration_seconds_count{execution_mode="docker",status="FAILED"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected %q in worker metrics output:\n%s", want, body)
		}
	}
}
