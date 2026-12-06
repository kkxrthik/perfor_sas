package handlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/kkxrthik/perfor_sas/backend/internal/middleware"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
	"github.com/kkxrthik/perfor_sas/backend/internal/service"
)

// TestResultManager defines operations required by TestResultHandler.
type TestResultManager interface {
	GetResultsByJob(ctx context.Context, userID, jobID string) (service.TestResultResponse, error)
	GetDashboardSummary(ctx context.Context, userID string) (repository.DashboardSummary, error)
}

// TestResultHandler handles HTTP requests for GET /api/tests/{id}/results.
type TestResultHandler struct {
	results TestResultManager
}

// NewTestResultHandler constructs a TestResultHandler backed by TestResultManager.
func NewTestResultHandler(results TestResultManager) *TestResultHandler {
	return &TestResultHandler{results: results}
}

// GetByJob handles GET /api/tests/{id}/results.
func (h *TestResultHandler) GetByJob(w http.ResponseWriter, r *http.Request) {
	if h.results == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "test results service unavailable")
		return
	}
	identity, ok := middleware.AuthIdentityFromContext(r.Context())
	if !ok {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	resp, err := h.results.GetResultsByJob(r.Context(), identity.UserID, r.PathValue("id"))
	if err != nil {
		var valErr *service.ValidationError
		switch {
		case errors.As(err, &valErr):
			writeJSONError(w, http.StatusBadRequest, valErr.Message)
		case errors.Is(err, service.ErrForbidden):
			writeJSONError(w, http.StatusForbidden, "forbidden")
		case errors.Is(err, service.ErrTestJobNotFound):
			writeJSONError(w, http.StatusNotFound, "test job not found")
		case errors.Is(err, service.ErrTestResultNotFound):
			writeJSONError(w, http.StatusNotFound, "test results not available")
		case errors.Is(err, service.ErrServiceUnavailable):
			writeJSONError(w, http.StatusServiceUnavailable, "test results service unavailable")
		default:
			writeJSONError(w, http.StatusInternalServerError, "internal server error")
		}
		return
	}

	writeJSON(w, http.StatusOK, resp)
}

// DashboardSummary handles GET /api/dashboard/summary.
func (h *TestResultHandler) DashboardSummary(w http.ResponseWriter, r *http.Request) {
	if h.results == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "test results service unavailable")
		return
	}
	identity, ok := middleware.AuthIdentityFromContext(r.Context())
	if !ok {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized")
		return
	}

	summary, err := h.results.GetDashboardSummary(r.Context(), identity.UserID)
	if err != nil {
		if errors.Is(err, service.ErrServiceUnavailable) {
			writeJSONError(w, http.StatusServiceUnavailable, "test results service unavailable")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	writeJSON(w, http.StatusOK, summary)
}
