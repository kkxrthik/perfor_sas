package handlers

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/kkxrthik/perfor_sas/backend/internal/service"
)

// HealthChecker defines the liveness check contract required by HealthHandler.
type HealthChecker interface {
	Check() service.HealthReport
}

// ReadinessChecker defines the readiness check contract required by ReadyHandler.
type ReadinessChecker interface {
	CheckReadiness(ctx context.Context) (service.ReadinessReport, bool)
}

// HealthHandler handles HTTP requests for GET /health.
type HealthHandler struct {
	checker HealthChecker
}

// NewHealthHandler creates a HealthHandler backed by the provided HealthChecker.
func NewHealthHandler(checker HealthChecker) *HealthHandler {
	return &HealthHandler{checker: checker}
}

// ServeHTTP responds to GET /health with the service health report as JSON.
func (h *HealthHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	writeJSON(w, http.StatusOK, h.checker.Check())
}

// ReadyHandler handles HTTP requests for GET /health/ready.
type ReadyHandler struct {
	checker ReadinessChecker
}

// NewReadyHandler creates a ReadyHandler backed by the provided ReadinessChecker.
func NewReadyHandler(checker ReadinessChecker) *ReadyHandler {
	return &ReadyHandler{checker: checker}
}

// ServeHTTP responds to GET /health/ready with database readiness status as JSON.
func (h *ReadyHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	report, ready := h.checker.CheckReadiness(r.Context())
	statusCode := http.StatusOK
	if !ready {
		statusCode = http.StatusServiceUnavailable
	}
	writeJSON(w, statusCode, report)
}

func writeJSON(w http.ResponseWriter, statusCode int, payload any) {
	encoded, err := json.Marshal(payload)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to encode response")
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(statusCode)
	_, _ = w.Write(encoded)
}

func writeJSONError(w http.ResponseWriter, statusCode int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}
