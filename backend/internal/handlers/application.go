package handlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/kkxrthik/perfor_sas/backend/internal/middleware"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/service"
)

// ApplicationManager defines application and endpoint operations required by ApplicationHandler.
type ApplicationManager interface {
	CreateApplication(ctx context.Context, userID, name, description string) (models.Application, error)
	ListApplications(ctx context.Context, userID string) ([]models.Application, error)
	GetApplicationDetails(ctx context.Context, userID, appID string) (service.ApplicationDetail, error)
	UpdateApplication(ctx context.Context, userID, appID, name, description string) (models.Application, error)
	DeleteApplication(ctx context.Context, userID, appID string) error

	RegisterEndpoint(ctx context.Context, userID, appID, rawURL, method, authType string) (models.Endpoint, error)
	ListEndpoints(ctx context.Context, userID, appID string) ([]models.Endpoint, error)
	UpdateEndpoint(ctx context.Context, userID, endpointID, rawURL, method, authType string) (models.Endpoint, error)
	DeleteEndpoint(ctx context.Context, userID, endpointID string) error
}

// ApplicationHandler handles HTTP endpoints for /api/applications and /api/endpoints.
type ApplicationHandler struct {
	apps ApplicationManager
}

// NewApplicationHandler constructs an ApplicationHandler backed by ApplicationManager.
func NewApplicationHandler(apps ApplicationManager) *ApplicationHandler {
	return &ApplicationHandler{apps: apps}
}

type applicationRequest struct {
	ApplicationName string `json:"application_name"`
	Description     string `json:"description"`
}

type endpointRequest struct {
	EndpointURL string `json:"endpoint_url"`
	HTTPMethod  string `json:"http_method"`
	AuthType    string `json:"auth_type"`
}

// CreateApplication handles POST /api/applications.
func (h *ApplicationHandler) CreateApplication(w http.ResponseWriter, r *http.Request) {
	identity, ok := requireCaller(w, r, h.apps)
	if !ok {
		return
	}

	var req applicationRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	app, err := h.apps.CreateApplication(r.Context(), identity.UserID, req.ApplicationName, req.Description)
	if err != nil {
		handleApplicationError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]models.Application{"application": app})
}

// ListApplications handles GET /api/applications.
func (h *ApplicationHandler) ListApplications(w http.ResponseWriter, r *http.Request) {
	identity, ok := requireCaller(w, r, h.apps)
	if !ok {
		return
	}

	apps, err := h.apps.ListApplications(r.Context(), identity.UserID)
	if err != nil {
		handleApplicationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]models.Application{"applications": apps})
}

// GetApplication handles GET /api/applications/{id}.
func (h *ApplicationHandler) GetApplication(w http.ResponseWriter, r *http.Request) {
	identity, ok := requireCaller(w, r, h.apps)
	if !ok {
		return
	}

	detail, err := h.apps.GetApplicationDetails(r.Context(), identity.UserID, r.PathValue("id"))
	if err != nil {
		handleApplicationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

// UpdateApplication handles PUT /api/applications/{id}.
func (h *ApplicationHandler) UpdateApplication(w http.ResponseWriter, r *http.Request) {
	identity, ok := requireCaller(w, r, h.apps)
	if !ok {
		return
	}

	var req applicationRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	app, err := h.apps.UpdateApplication(r.Context(), identity.UserID, r.PathValue("id"), req.ApplicationName, req.Description)
	if err != nil {
		handleApplicationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]models.Application{"application": app})
}

// DeleteApplication handles DELETE /api/applications/{id}.
func (h *ApplicationHandler) DeleteApplication(w http.ResponseWriter, r *http.Request) {
	identity, ok := requireCaller(w, r, h.apps)
	if !ok {
		return
	}

	if err := h.apps.DeleteApplication(r.Context(), identity.UserID, r.PathValue("id")); err != nil {
		handleApplicationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "application deleted"})
}

// RegisterEndpoint handles POST /api/applications/{id}/endpoints.
func (h *ApplicationHandler) RegisterEndpoint(w http.ResponseWriter, r *http.Request) {
	identity, ok := requireCaller(w, r, h.apps)
	if !ok {
		return
	}

	var req endpointRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	ep, err := h.apps.RegisterEndpoint(
		r.Context(),
		identity.UserID,
		r.PathValue("id"),
		req.EndpointURL,
		req.HTTPMethod,
		req.AuthType,
	)
	if err != nil {
		handleApplicationError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]models.Endpoint{"endpoint": ep})
}

// ListEndpoints handles GET /api/applications/{id}/endpoints.
func (h *ApplicationHandler) ListEndpoints(w http.ResponseWriter, r *http.Request) {
	identity, ok := requireCaller(w, r, h.apps)
	if !ok {
		return
	}

	endpoints, err := h.apps.ListEndpoints(r.Context(), identity.UserID, r.PathValue("id"))
	if err != nil {
		handleApplicationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]models.Endpoint{"endpoints": endpoints})
}

// UpdateEndpoint handles PUT /api/endpoints/{id}.
func (h *ApplicationHandler) UpdateEndpoint(w http.ResponseWriter, r *http.Request) {
	identity, ok := requireCaller(w, r, h.apps)
	if !ok {
		return
	}

	var req endpointRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	ep, err := h.apps.UpdateEndpoint(
		r.Context(),
		identity.UserID,
		r.PathValue("id"),
		req.EndpointURL,
		req.HTTPMethod,
		req.AuthType,
	)
	if err != nil {
		handleApplicationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]models.Endpoint{"endpoint": ep})
}

// DeleteEndpoint handles DELETE /api/endpoints/{id}.
func (h *ApplicationHandler) DeleteEndpoint(w http.ResponseWriter, r *http.Request) {
	identity, ok := requireCaller(w, r, h.apps)
	if !ok {
		return
	}

	if err := h.apps.DeleteEndpoint(r.Context(), identity.UserID, r.PathValue("id")); err != nil {
		handleApplicationError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "endpoint deleted"})
}

func requireCaller(w http.ResponseWriter, r *http.Request, mgr ApplicationManager) (service.AuthIdentity, bool) {
	if mgr == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "application service unavailable")
		return service.AuthIdentity{}, false
	}
	identity, ok := middleware.AuthIdentityFromContext(r.Context())
	if !ok {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized")
		return service.AuthIdentity{}, false
	}
	return identity, true
}

func handleApplicationError(w http.ResponseWriter, err error) {
	var valErr *service.ValidationError
	switch {
	case errors.As(err, &valErr):
		writeJSONError(w, http.StatusBadRequest, valErr.Message)
	case errors.Is(err, service.ErrForbidden):
		writeJSONError(w, http.StatusForbidden, "forbidden")
	case errors.Is(err, service.ErrApplicationNotFound):
		writeJSONError(w, http.StatusNotFound, "application not found")
	case errors.Is(err, service.ErrEndpointNotFound):
		writeJSONError(w, http.StatusNotFound, "endpoint not found")
	case errors.Is(err, service.ErrServiceUnavailable):
		writeJSONError(w, http.StatusServiceUnavailable, "application service unavailable")
	default:
		writeJSONError(w, http.StatusInternalServerError, "internal server error")
	}
}
