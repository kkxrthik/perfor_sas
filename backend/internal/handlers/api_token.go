package handlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/kkxrthik/perfor_sas/backend/internal/middleware"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/service"
)

type APITokenManager interface {
	Create(context.Context, string, models.CreateAPITokenRequest) (models.CreatedAPITokenResult, error)
	List(context.Context, string) ([]models.APIToken, error)
	Revoke(context.Context, string, string) (models.APIToken, error)
}
type APITokenHandler struct{ tokens APITokenManager }

func NewAPITokenHandler(tokens APITokenManager) *APITokenHandler {
	return &APITokenHandler{tokens: tokens}
}
func (h *APITokenHandler) Create(w http.ResponseWriter, r *http.Request) {
	id, ok := middleware.AuthIdentityFromContext(r.Context())
	if !ok {
		writeJSONError(w, 401, "unauthorized")
		return
	}
	var req models.CreateAPITokenRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeJSONError(w, 400, err.Error())
		return
	}
	result, err := h.tokens.Create(r.Context(), id.UserID, req)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, 201, result)
}
func (h *APITokenHandler) List(w http.ResponseWriter, r *http.Request) {
	id, ok := middleware.AuthIdentityFromContext(r.Context())
	if !ok {
		writeJSONError(w, 401, "unauthorized")
		return
	}
	tokens, err := h.tokens.List(r.Context(), id.UserID)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"api_tokens": tokens})
}
func (h *APITokenHandler) Revoke(w http.ResponseWriter, r *http.Request) {
	id, ok := middleware.AuthIdentityFromContext(r.Context())
	if !ok {
		writeJSONError(w, 401, "unauthorized")
		return
	}
	tok, err := h.tokens.Revoke(r.Context(), id.UserID, r.PathValue("id"))
	if err != nil {
		h.fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]models.APIToken{"api_token": tok})
}
func (h *APITokenHandler) fail(w http.ResponseWriter, err error) {
	var v *service.ValidationError
	switch {
	case errors.As(err, &v):
		writeJSONError(w, 400, v.Message)
	case errors.Is(err, service.ErrAPITokenQuota):
		writeJSONError(w, 429, "active API token quota exceeded (maximum 10)")
	case errors.Is(err, service.ErrAPITokenNotFound):
		writeJSONError(w, 404, "API token not found")
	case errors.Is(err, service.ErrServiceUnavailable):
		writeJSONError(w, 503, "API token service unavailable")
	default:
		writeJSONError(w, 500, "internal server error")
	}
}
