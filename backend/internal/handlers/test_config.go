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

// TestConfigManager defines operations required by TestConfigHandler.
type TestConfigManager interface {
	Preview(ctx context.Context, input models.TestConfigInput) (models.TestConfigurationPreview, error)
	Create(ctx context.Context, userID string, input models.TestConfigInput) (models.TestConfiguration, error)
	List(ctx context.Context, userID string) ([]models.TestConfiguration, error)
	Get(ctx context.Context, userID, configID string) (models.TestConfiguration, error)
	GetPreview(ctx context.Context, userID, configID string) (models.TestConfigurationPreview, error)
	Update(ctx context.Context, userID, configID string, input models.TestConfigInput) (models.TestConfiguration, error)
	Delete(ctx context.Context, userID, configID string) error
	Limits() models.TestPlatformLimits
}

// TestConfigHandler handles HTTP requests for /api/test-configs endpoints.
type TestConfigHandler struct {
	configs TestConfigManager
}

// NewTestConfigHandler constructs a TestConfigHandler backed by TestConfigManager.
func NewTestConfigHandler(configs TestConfigManager) *TestConfigHandler {
	return &TestConfigHandler{configs: configs}
}

// Preview handles POST /api/test-configs/preview.
func (h *TestConfigHandler) Preview(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireTestConfigCaller(w, r, h.configs); !ok {
		return
	}

	var input models.TestConfigInput
	if err := h.decodeTestConfigBody(w, r, &input); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	preview, err := h.configs.Preview(r.Context(), input)
	if err != nil {
		handleTestConfigError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]models.TestConfigurationPreview{"preview": preview})
}

// Create handles POST /api/test-configs.
func (h *TestConfigHandler) Create(w http.ResponseWriter, r *http.Request) {
	identity, ok := requireTestConfigCaller(w, r, h.configs)
	if !ok {
		return
	}

	var input models.TestConfigInput
	if err := h.decodeTestConfigBody(w, r, &input); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	created, err := h.configs.Create(r.Context(), identity.UserID, input)
	if err != nil {
		handleTestConfigError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]models.TestConfiguration{"test_configuration": created})
}

// List handles GET /api/test-configs.
func (h *TestConfigHandler) List(w http.ResponseWriter, r *http.Request) {
	identity, ok := requireTestConfigCaller(w, r, h.configs)
	if !ok {
		return
	}

	items, err := h.configs.List(r.Context(), identity.UserID)
	if err != nil {
		handleTestConfigError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]models.TestConfiguration{"test_configurations": items})
}

// Get handles GET /api/test-configs/{id}.
func (h *TestConfigHandler) Get(w http.ResponseWriter, r *http.Request) {
	identity, ok := requireTestConfigCaller(w, r, h.configs)
	if !ok {
		return
	}

	item, err := h.configs.Get(r.Context(), identity.UserID, r.PathValue("id"))
	if err != nil {
		handleTestConfigError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]models.TestConfiguration{"test_configuration": item})
}

// GetPreview handles GET /api/test-configs/{id}/preview.
func (h *TestConfigHandler) GetPreview(w http.ResponseWriter, r *http.Request) {
	identity, ok := requireTestConfigCaller(w, r, h.configs)
	if !ok {
		return
	}

	preview, err := h.configs.GetPreview(r.Context(), identity.UserID, r.PathValue("id"))
	if err != nil {
		handleTestConfigError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]models.TestConfigurationPreview{"preview": preview})
}

// Update handles PUT /api/test-configs/{id}.
func (h *TestConfigHandler) Update(w http.ResponseWriter, r *http.Request) {
	identity, ok := requireTestConfigCaller(w, r, h.configs)
	if !ok {
		return
	}

	var input models.TestConfigInput
	if err := h.decodeTestConfigBody(w, r, &input); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	updated, err := h.configs.Update(r.Context(), identity.UserID, r.PathValue("id"), input)
	if err != nil {
		handleTestConfigError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]models.TestConfiguration{"test_configuration": updated})
}

// Delete handles DELETE /api/test-configs/{id}.
func (h *TestConfigHandler) Delete(w http.ResponseWriter, r *http.Request) {
	identity, ok := requireTestConfigCaller(w, r, h.configs)
	if !ok {
		return
	}

	if err := h.configs.Delete(r.Context(), identity.UserID, r.PathValue("id")); err != nil {
		handleTestConfigError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "test configuration deleted"})
}

func (h *TestConfigHandler) decodeTestConfigBody(w http.ResponseWriter, r *http.Request, dst *models.TestConfigInput) error {
	maxBytes := int64(h.configs.Limits().MaxRequestSizeBytes) + 64*1024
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

func requireTestConfigCaller(w http.ResponseWriter, r *http.Request, mgr TestConfigManager) (service.AuthIdentity, bool) {
	if mgr == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "test configuration service unavailable")
		return service.AuthIdentity{}, false
	}
	identity, ok := middleware.AuthIdentityFromContext(r.Context())
	if !ok {
		writeJSONError(w, http.StatusUnauthorized, "unauthorized")
		return service.AuthIdentity{}, false
	}
	return identity, true
}

func handleTestConfigError(w http.ResponseWriter, err error) {
	var valErr *service.ValidationError
	switch {
	case errors.As(err, &valErr):
		writeJSONError(w, http.StatusBadRequest, valErr.Message)
	case errors.Is(err, service.ErrForbidden):
		writeJSONError(w, http.StatusForbidden, "forbidden")
	case errors.Is(err, service.ErrTestConfigNotFound):
		writeJSONError(w, http.StatusNotFound, "test configuration not found")
	case errors.Is(err, service.ErrServiceUnavailable):
		writeJSONError(w, http.StatusServiceUnavailable, "test configuration service unavailable")
	default:
		writeJSONError(w, http.StatusInternalServerError, "internal server error")
	}
}
