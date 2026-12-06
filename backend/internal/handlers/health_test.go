package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kkxrthik/perfor_sas/backend/internal/service"
)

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
