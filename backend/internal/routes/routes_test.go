package routes

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kkxrthik/perfor_sas/backend/internal/config"
	"github.com/kkxrthik/perfor_sas/backend/internal/handlers"
	"github.com/kkxrthik/perfor_sas/backend/internal/service"
)

type stubDBPinger struct {
	err error
}

func (s stubDBPinger) Ping(context.Context) error {
	return s.err
}

func TestRouterHealthAndMiddleware(t *testing.T) {
	var logBuf bytes.Buffer
	logger := log.New(&logBuf, "", 0)
	fixedTime := time.Date(2026, 12, 6, 10, 30, 0, 0, time.UTC)

	svc := service.NewHealthServiceWithDeps("pertaas-backend", stubDBPinger{}, func() time.Time {
		return fixedTime
	})
	healthHandler := handlers.NewHealthHandler(svc)
	readyHandler := handlers.NewReadyHandler(svc)
	cfg := config.Config{
		ServiceName:        "pertaas-backend",
		CORSAllowedOrigins: []string{"http://localhost:5173"},
	}

	router := NewRouter(healthHandler, readyHandler, cfg, logger)

	t.Run("GET /health returns 200 and CORS headers", func(t *testing.T) {
		logBuf.Reset()
		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		req.Header.Set("Origin", "http://localhost:5173")
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status code = %d, want %d", rec.Code, http.StatusOK)
		}
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:5173" {
			t.Errorf("Access-Control-Allow-Origin = %q, want %q", got, "http://localhost:5173")
		}

		var body service.HealthReport
		if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
			t.Fatalf("failed to decode body: %v", err)
		}
		if body.Status != "ok" || body.Service != "pertaas-backend" || !body.Timestamp.Equal(fixedTime) {
			t.Errorf("unexpected health payload: %+v", body)
		}
		if !strings.Contains(logBuf.String(), "GET /health status=200") {
			t.Errorf("expected request log entry, got %q", logBuf.String())
		}
	})

	t.Run("GET /health/ready returns 200 when database is up", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status code = %d, want %d", rec.Code, http.StatusOK)
		}
		var body service.ReadinessReport
		if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
			t.Fatalf("failed to decode body: %v", err)
		}
		if body.Status != "ready" || body.Database != "up" {
			t.Errorf("unexpected readiness payload: %+v", body)
		}
	})

	t.Run("GET /health/ready returns 503 when database is down", func(t *testing.T) {
		downSvc := service.NewHealthServiceWithDeps(
			"pertaas-backend",
			stubDBPinger{err: errors.New("dial refused")},
			func() time.Time { return fixedTime },
		)
		downRouter := NewRouter(handlers.NewHealthHandler(downSvc), handlers.NewReadyHandler(downSvc), cfg, logger)

		req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
		rec := httptest.NewRecorder()

		downRouter.ServeHTTP(rec, req)

		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status code = %d, want %d", rec.Code, http.StatusServiceUnavailable)
		}
	})

	t.Run("OPTIONS /health succeeds for allowed origin", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodOptions, "/health", nil)
		req.Header.Set("Origin", "http://localhost:5173")
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("status code = %d, want %d", rec.Code, http.StatusNoContent)
		}
	})

	t.Run("POST /health returns 405 Method Not Allowed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/health", nil)
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("status code = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
		}
	})

	t.Run("unknown route returns 404 Not Found", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/unknown", nil)
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("status code = %d, want %d", rec.Code, http.StatusNotFound)
		}
	})
}
