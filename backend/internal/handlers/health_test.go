package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kkxrthik/perfor_sas/backend/internal/service"
)

type stubPinger struct {
	err error
}

func (s stubPinger) Ping(context.Context) error {
	return s.err
}

func TestHealthHandlerGet(t *testing.T) {
	fixedTime := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	svc := service.NewHealthServiceWithClock("pertaas-backend", func() time.Time {
		return fixedTime
	})
	handler := NewHealthHandler(svc)

	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status code = %d, want %d", rec.Code, http.StatusOK)
	}

	if contentType := rec.Header().Get("Content-Type"); contentType != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q, want %q", contentType, "application/json; charset=utf-8")
	}

	var payload struct {
		Status    string    `json:"status"`
		Service   string    `json:"service"`
		Timestamp time.Time `json:"timestamp"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&payload); err != nil {
		t.Fatalf("failed to decode response JSON: %v", err)
	}

	if payload.Status != "ok" {
		t.Errorf("status = %q, want %q", payload.Status, "ok")
	}
	if payload.Service != "pertaas-backend" {
		t.Errorf("service = %q, want %q", payload.Service, "pertaas-backend")
	}
	if !payload.Timestamp.Equal(fixedTime) {
		t.Errorf("timestamp = %v, want %v", payload.Timestamp, fixedTime)
	}
}

func TestHealthHandlerMethodNotAllowed(t *testing.T) {
	svc := service.NewHealthService("pertaas-backend")
	handler := NewHealthHandler(svc)

	req := httptest.NewRequest(http.MethodPost, "/health", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status code = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}

	if allow := rec.Header().Get("Allow"); allow != http.MethodGet {
		t.Errorf("Allow header = %q, want %q", allow, http.MethodGet)
	}
}

func TestReadyHandler(t *testing.T) {
	fixedTime := time.Date(2026, 12, 6, 11, 30, 0, 0, time.UTC)

	t.Run("returns 200 when database ping succeeds", func(t *testing.T) {
		svc := service.NewHealthServiceWithDeps("pertaas-backend", stubPinger{}, func() time.Time {
			return fixedTime
		})
		handler := NewReadyHandler(svc)

		req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("status code = %d, want %d", rec.Code, http.StatusOK)
		}

		var payload service.ReadinessReport
		if err := json.NewDecoder(rec.Body).Decode(&payload); err != nil {
			t.Fatalf("failed to decode JSON: %v", err)
		}
		if payload.Status != "ready" || payload.Database != "up" || payload.Service != "pertaas-backend" {
			t.Errorf("unexpected readiness payload: %+v", payload)
		}
		if !payload.Timestamp.Equal(fixedTime) {
			t.Errorf("timestamp = %v, want %v", payload.Timestamp, fixedTime)
		}
	})

	t.Run("returns 503 and hides credentials when database ping fails", func(t *testing.T) {
		svc := service.NewHealthServiceWithDeps(
			"pertaas-backend",
			stubPinger{err: errors.New("postgres://secretuser:secretpass@localhost:5432/pertaas failed")},
			func() time.Time { return fixedTime },
		)
		handler := NewReadyHandler(svc)

		req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status code = %d, want %d", rec.Code, http.StatusServiceUnavailable)
		}

		bodyStr := rec.Body.String()
		if strings.Contains(bodyStr, "secretuser") || strings.Contains(bodyStr, "secretpass") {
			t.Fatalf("readiness response leaked database credentials: %s", bodyStr)
		}

		var payload service.ReadinessReport
		if err := json.Unmarshal([]byte(bodyStr), &payload); err != nil {
			t.Fatalf("failed to decode JSON: %v", err)
		}
		if payload.Status != "not_ready" || payload.Database != "unavailable" {
			t.Errorf("unexpected readiness payload: %+v", payload)
		}
	})

	t.Run("returns 503 when database is nil", func(t *testing.T) {
		svc := service.NewHealthServiceWithClock("pertaas-backend", func() time.Time {
			return fixedTime
		})
		handler := NewReadyHandler(svc)

		req := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("status code = %d, want %d", rec.Code, http.StatusServiceUnavailable)
		}
	})

	t.Run("returns 405 on non-GET", func(t *testing.T) {
		svc := service.NewHealthService("pertaas-backend")
		handler := NewReadyHandler(svc)

		req := httptest.NewRequest(http.MethodPost, "/health/ready", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("status code = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
		}
	})
}
