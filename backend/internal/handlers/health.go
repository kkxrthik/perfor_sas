package handlers

import (
	"encoding/json"
	"net/http"

	"github.com/kkxrthik/perfor_sas/backend/internal/service"
)

// HealthChecker defines the health check contract required by HealthHandler.
type HealthChecker interface {
	Check() service.HealthReport
}

// HealthHandler handles HTTP requests for the health endpoint.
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

	report := h.checker.Check()
	payload, err := json.Marshal(report)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to encode health response")
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

func writeJSONError(w http.ResponseWriter, statusCode int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(statusCode)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}
