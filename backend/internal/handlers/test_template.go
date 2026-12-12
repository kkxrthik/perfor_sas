package handlers

import (
	"errors"
	"net/http"

	"github.com/kkxrthik/perfor_sas/backend/internal/middleware"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
	"github.com/kkxrthik/perfor_sas/backend/internal/service"
)

type TestTemplateHandler struct{ templates *service.TestTemplateService }

func NewTestTemplateHandler(s *service.TestTemplateService) *TestTemplateHandler {
	return &TestTemplateHandler{templates: s}
}
func templateCaller(r *http.Request) (string, bool) {
	i, ok := middleware.AuthIdentityFromContext(r.Context())
	return i.UserID, ok
}
func (h *TestTemplateHandler) List(w http.ResponseWriter, r *http.Request) {
	u, ok := templateCaller(r)
	if !ok {
		writeJSONError(w, 401, "unauthorized")
		return
	}
	items, e := h.templates.List(r.Context(), u, r.URL.Query().Get("category"), r.URL.Query().Get("type"))
	if e != nil {
		h.fail(w, e)
		return
	}
	writeJSON(w, 200, map[string]any{"templates": items})
}
func (h *TestTemplateHandler) Get(w http.ResponseWriter, r *http.Request) {
	u, ok := templateCaller(r)
	if !ok {
		writeJSONError(w, 401, "unauthorized")
		return
	}
	t, e := h.templates.Get(r.Context(), u, r.PathValue("id"))
	if e != nil {
		h.fail(w, e)
		return
	}
	writeJSON(w, 200, map[string]any{"template": t})
}
func (h *TestTemplateHandler) Use(w http.ResponseWriter, r *http.Request) {
	u, ok := templateCaller(r)
	if !ok {
		writeJSONError(w, 401, "unauthorized")
		return
	}
	cfg, e := h.templates.Use(r.Context(), u, r.PathValue("id"))
	if e != nil {
		h.fail(w, e)
		return
	}
	writeJSON(w, 200, map[string]any{"configuration": cfg})
}
func (h *TestTemplateHandler) Create(w http.ResponseWriter, r *http.Request) {
	u, ok := templateCaller(r)
	if !ok {
		writeJSONError(w, 401, "unauthorized")
		return
	}
	var in models.TestTemplateInput
	if e := decodeJSONBody(w, r, &in); e != nil {
		writeJSONError(w, 400, e.Error())
		return
	}
	t, e := h.templates.Create(r.Context(), u, in)
	if e != nil {
		h.fail(w, e)
		return
	}
	writeJSON(w, 201, map[string]any{"template": t})
}
func (h *TestTemplateHandler) Update(w http.ResponseWriter, r *http.Request) {
	u, ok := templateCaller(r)
	if !ok {
		writeJSONError(w, 401, "unauthorized")
		return
	}
	var in models.TestTemplateInput
	if e := decodeJSONBody(w, r, &in); e != nil {
		writeJSONError(w, 400, e.Error())
		return
	}
	t, e := h.templates.Update(r.Context(), u, r.PathValue("id"), in)
	if e != nil {
		h.fail(w, e)
		return
	}
	writeJSON(w, 200, map[string]any{"template": t})
}
func (h *TestTemplateHandler) Delete(w http.ResponseWriter, r *http.Request) {
	u, ok := templateCaller(r)
	if !ok {
		writeJSONError(w, 401, "unauthorized")
		return
	}
	if e := h.templates.Delete(r.Context(), u, r.PathValue("id")); e != nil {
		h.fail(w, e)
		return
	}
	writeJSON(w, 200, map[string]string{"status": "DELETED"})
}
func (h *TestTemplateHandler) fail(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, service.ErrForbidden):
		writeJSONError(w, http.StatusForbidden, "forbidden")
	case errors.Is(e, service.ErrServiceUnavailable):
		writeJSONError(w, http.StatusServiceUnavailable, "template service unavailable")
	case errors.Is(e, service.ErrForbiddenTemplate):
		writeJSONError(w, 403, "forbidden")
	case errors.Is(e, repository.ErrTestTemplateNotFound), errors.Is(e, service.ErrTestConfigNotFound):
		writeJSONError(w, 404, e.Error())
	case errors.Is(e, service.ErrInvalidTemplate):
		writeJSONError(w, 400, e.Error())
	default:
		writeJSONError(w, 500, "template request failed")
	}
}
