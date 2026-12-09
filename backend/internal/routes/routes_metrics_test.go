package routes

import (
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
	"github.com/kkxrthik/perfor_sas/backend/internal/handlers"
	"github.com/kkxrthik/perfor_sas/backend/internal/metrics"
	"github.com/kkxrthik/perfor_sas/backend/internal/service"
)

func TestRouterPrometheusMetricsEndpointAndMiddleware(t *testing.T) {
	collector := metrics.NewCollector(nil)
	healthSvc := service.NewHealthServiceWithDeps("pertaas-backend", stubDBPinger{}, nil)

	router := NewRouterWithDeps(RouterDeps{
		Health:           handlers.NewHealthHandler(healthSvc),
		Ready:            handlers.NewReadyHandler(healthSvc),
		MetricsCollector: collector,
	}, config.Config{
		ServiceName:        "pertaas-backend",
		CORSAllowedOrigins: []string{"http://localhost:5173"},
	}, log.New(httptest.NewRecorder(), "", 0))

	// Generate normal 200 and 404 traffic first.
	for _, tc := range []struct {
		method string
		path   string
		code   int
	}{
		{http.MethodGet, "/health", http.StatusOK},
		{http.MethodGet, "/health/ready", http.StatusOK},
		{http.MethodGet, "/api/does-not-exist", http.StatusNotFound},
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != tc.code {
			t.Fatalf("%s %s = %d, want %d", tc.method, tc.path, rec.Code, tc.code)
		}
	}

	scrapeRec := httptest.NewRecorder()
	router.ServeHTTP(scrapeRec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if scrapeRec.Code != http.StatusOK {
		t.Fatalf("GET /metrics status = %d, want 200", scrapeRec.Code)
	}
	body := scrapeRec.Body.String()

	for _, want := range []string{
		`pertaas_backend_requests_total{method="GET",route="/health",status="200"} 1`,
		`pertaas_backend_requests_total{method="GET",route="/health/ready",status="200"} 1`,
		`pertaas_backend_requests_total{method="GET",route="not_found",status="404"} 1`,
		`pertaas_backend_errors_total{error_class="4xx",method="GET",route="not_found",status="404"} 1`,
		`pertaas_backend_request_duration_seconds_count{method="GET",route="/health",status="200"} 1`,
		`pertaas_active_test_jobs`,
		`pertaas_queued_test_jobs`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected %q in /metrics output:\n%s", want, body)
		}
	}
}
