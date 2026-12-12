package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/kkxrthik/perfor_sas/backend/internal/middleware"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/service"
)

// TestJobManager defines operations required by TestJobHandler.
type TestJobManager interface {
	SubmitTest(ctx context.Context, userID string, req models.SubmitTestRequest) (models.TestJob, error)
	ListJobs(ctx context.Context, userID string) ([]models.TestJob, error)
	GetJob(ctx context.Context, userID, jobID string) (models.TestJob, error)
	StopJob(ctx context.Context, userID, jobID string) (models.TestJob, error)
	Limits() models.TestPlatformLimits
}

// TestJobHandler handles HTTP requests for /api/tests endpoints.
type TestJobHandler struct {
	jobs TestJobManager
}

// NewTestJobHandler constructs a TestJobHandler backed by TestJobManager.
func NewTestJobHandler(jobs TestJobManager) *TestJobHandler {
	return &TestJobHandler{jobs: jobs}
}

// Submit handles POST /api/tests.
func (h *TestJobHandler) Submit(w http.ResponseWriter, r *http.Request) {
	identity, ok := requireTestJobCaller(w, r, h.jobs)
	if !ok {
		return
	}

	var req models.SubmitTestRequest
	if err := h.decodeSubmitBody(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	job, err := h.jobs.SubmitTest(r.Context(), identity.UserID, req)
	if err != nil {
		handleTestJobError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]models.TestJob{"job": job})
}

// List handles GET /api/tests.
func (h *TestJobHandler) List(w http.ResponseWriter, r *http.Request) {
	identity, ok := requireTestJobCaller(w, r, h.jobs)
	if !ok {
		return
	}

	jobs, err := h.jobs.ListJobs(r.Context(), identity.UserID)
	if err != nil {
		handleTestJobError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]models.TestJob{"jobs": jobs})
}

// Get handles GET /api/tests/{id}.
func (h *TestJobHandler) Get(w http.ResponseWriter, r *http.Request) {
	identity, ok := requireTestJobCaller(w, r, h.jobs)
	if !ok {
		return
	}

	job, err := h.jobs.GetJob(r.Context(), identity.UserID, r.PathValue("id"))
	if err != nil {
		handleTestJobError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]models.TestJob{"job": job})
}

func (h *TestJobHandler) Workers(w http.ResponseWriter, r *http.Request) {
	identity, ok := requireTestJobCaller(w, r, h.jobs)
	if !ok {
		return
	}
	lister, ok := h.jobs.(interface {
		ListDistributedWorkers(context.Context, string, string) ([]models.DistributedWorkerJob, error)
	})
	if !ok {
		writeJSONError(w, http.StatusServiceUnavailable, "distributed worker details unavailable")
		return
	}
	items, err := lister.ListDistributedWorkers(r.Context(), identity.UserID, r.PathValue("id"))
	if err != nil {
		handleTestJobError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"workers": items})
}

// Stop handles POST /api/tests/{id}/stop.
func (h *TestJobHandler) Stop(w http.ResponseWriter, r *http.Request) {
	identity, ok := requireTestJobCaller(w, r, h.jobs)
	if !ok {
		return
	}

	job, err := h.jobs.StopJob(r.Context(), identity.UserID, r.PathValue("id"))
	if err != nil {
		handleTestJobError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]models.TestJob{"job": job})
}

func (h *TestJobHandler) decodeSubmitBody(w http.ResponseWriter, r *http.Request, dst *models.SubmitTestRequest) error {
	maxBytes := int64(h.jobs.Limits().MaxRequestSizeBytes) + 64*1024
	if maxBytes < 64*1024 {
		maxBytes = 1 << 20
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)

	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return errors.New("request body exceeds maximum allowed payload size")
		}
		if errors.Is(err, io.EOF) {
			return errors.New("request body is required")
		}
		return errors.New("invalid JSON request body")
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("request body must contain a single JSON object")
	}
	return nil
}

func requireTestJobCaller(w http.ResponseWriter, r *http.Request, mgr TestJobManager) (service.AuthIdentity, bool) {
	if mgr == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "test job service unavailable")
		return service.AuthIdentity{}, false
	}
	identity, ok := middleware.AuthIdentityFromContext(r.Context())
	if !ok {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized")
		return service.AuthIdentity{}, false
	}
	return identity, true
}

func handleTestJobError(w http.ResponseWriter, err error) {
	var valErr *service.ValidationError
	switch {
	case errors.As(err, &valErr):
		writeJSONError(w, http.StatusBadRequest, valErr.Message)
	case errors.Is(err, service.ErrForbidden):
		writeJSONError(w, http.StatusForbidden, "forbidden")
	case errors.Is(err, service.ErrEndpointNotFound):
		writeJSONError(w, http.StatusNotFound, "endpoint not found")
	case errors.Is(err, service.ErrTestJobNotFound):
		writeJSONError(w, http.StatusNotFound, "test job not found")
	case errors.Is(err, service.ErrInvalidJobTransition):
		writeJSONError(w, http.StatusConflict, "job cannot be stopped in its current state")
	case errors.Is(err, service.ErrConcurrencyLimitExceeded):
		writeJSONError(w, http.StatusTooManyRequests, "active test job concurrency limit exceeded")
	case errors.Is(err, service.ErrServiceUnavailable):
		writeJSONError(w, http.StatusServiceUnavailable, "test job service unavailable")
	default:
		writeJSONError(w, http.StatusInternalServerError, "internal server error")
	}
}
