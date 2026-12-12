package metrics

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type stubQueueReader struct {
	queued int
	active int
	err    error
}

func (s stubQueueReader) CountQueueAndActive(context.Context) (int, int, error) {
	return s.queued, s.active, s.err
}

func TestCollectorScrapeOutputAndWorkerMetrics(t *testing.T) {
	c := NewCollector(stubQueueReader{queued: 4, active: 2})

	c.IncInFlightRequests()
	c.ObserveHTTPRequest(http.MethodGet, "/api/tests/{id}", "200", http.StatusOK, 45*time.Millisecond)
	c.ObserveHTTPRequest(http.MethodPost, "/api/tests", "500", http.StatusInternalServerError, 120*time.Millisecond)
	c.ObserveHTTPRequest(http.MethodGet, "not_found", "404", http.StatusNotFound, 5*time.Millisecond)
	c.DecInFlightRequests()

	c.RecordWorkerStarted("docker")
	c.UpdateWorkerResources("docker", "job-1", 32.5, 64*1024*1024)
	c.UpdateWorkerResources("docker", "job-2", 17.5, 32*1024*1024)

	body := scrapeBody(t, c)

	for _, want := range []string{
		`pertaas_backend_requests_total{method="GET",route="/api/tests/{id}",status="200"} 1`,
		`pertaas_backend_requests_total{method="POST",route="/api/tests",status="500"} 1`,
		`pertaas_backend_errors_total{error_class="5xx",method="POST",route="/api/tests",status="500"} 1`,
		`pertaas_backend_errors_total{error_class="4xx",method="GET",route="not_found",status="404"} 1`,
		`pertaas_backend_request_duration_seconds_count{method="POST",route="/api/tests",status="500"} 1`,
		`pertaas_active_test_jobs 2`,
		`pertaas_queued_test_jobs 4`,
		`pertaas_db_up 1`,
		`pertaas_running_workers{execution_mode="docker"} 1`,
		`pertaas_worker_cpu_usage_percent{execution_mode="docker"} 50`,
		`pertaas_worker_memory_usage_bytes{execution_mode="docker"} 1.00663296e+08`,
		`go_goroutines`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected %q in scrape output:\n%s", want, body)
		}
	}

	// Clearing job-1 leaves job-2 active; finishing worker clears running_workers and records duration + failure.
	c.ClearWorkerResources("docker", "job-1")
	c.ObserveWorkerResourceUsage("docker", 1.75, 64*1024*1024)
	c.RecordWorkerFinished("docker", "FAILED", "execution_error", 3*time.Second)
	c.RecordDistributedTestStarted()
	c.RecordDistributedWorkerReady(2 * time.Second)
	c.RecordDistributedWorkerFinished(true, 5*time.Second, true)
	c.RecordDistributedTestFinished("COMPLETED")

	body = scrapeBody(t, c)
	for _, want := range []string{
		`pertaas_running_workers{execution_mode="docker"} 0`,
		`pertaas_worker_cpu_usage_percent{execution_mode="docker"} 17.5`,
		`pertaas_worker_cpu_seconds_total{execution_mode="docker"} 1.75`,
		`pertaas_worker_failures_total{execution_mode="docker",reason="execution_error"} 1`,
		`pertaas_test_jobs_finished_total{execution_mode="docker",status="FAILED"} 1`,
		`pertaas_job_execution_duration_seconds_count{execution_mode="docker",status="FAILED"} 1`,
		`pertaas_distributed_active_tests 0`,
		`pertaas_distributed_worker_pods 0`,
		`pertaas_distributed_worker_startup_seconds_count 1`,
		`pertaas_distributed_worker_execution_seconds_count 1`,
		`pertaas_distributed_worker_failures_total 1`,
		`pertaas_distributed_tests_completed_total{status="COMPLETED"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected %q in scrape output after completion:\n%s", want, body)
		}
	}
}

func TestCollectorQueueFallbackOnNilOrErrorReader(t *testing.T) {
	c := NewCollector(nil)
	c.RecordJobEnqueued()
	c.RecordJobEnqueued()
	c.RecordJobClaimed()

	body := scrapeBody(t, c)
	if !strings.Contains(body, "pertaas_queued_test_jobs 1") || !strings.Contains(body, "pertaas_active_test_jobs 1") {
		t.Fatalf("unexpected fallback queue metrics:\n%s", body)
	}

	// Simulate DB error while falling back cleanly without failing /metrics HTTP status.
	c.SetQueueReader(stubQueueReader{err: errors.New("db unavailable")})
	body = scrapeBody(t, c)
	if !strings.Contains(body, "pertaas_db_up 0") {
		t.Fatalf("expected pertaas_db_up 0 when reader fails:\n%s", body)
	}
}

func scrapeBody(t *testing.T, c *Collector) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	c.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics status = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	return rec.Body.String()
}
