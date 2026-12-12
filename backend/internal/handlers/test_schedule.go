package handlers

import (
	"errors"
	"net/http"

	"github.com/kkxrthik/perfor_sas/backend/internal/middleware"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
	"github.com/kkxrthik/perfor_sas/backend/internal/service"
)

type TestScheduleHandler struct{ schedules *service.TestScheduleService }

func NewTestScheduleHandler(s *service.TestScheduleService) *TestScheduleHandler {
	return &TestScheduleHandler{schedules: s}
}
func (h *TestScheduleHandler) Create(w http.ResponseWriter, r *http.Request) {
	var in models.TestScheduleInput
	if err := decodeJSONBody(w, r, &in); err != nil {
		writeJSONError(w, 400, err.Error())
		return
	}
	u, ok := scheduleUser(r)
	if !ok {
		writeJSONError(w, 401, "unauthorized")
		return
	}
	x, e := h.schedules.Create(r.Context(), u, in)
	if e != nil {
		h.fail(w, e)
		return
	}
	writeJSON(w, 201, map[string]any{"schedule": x})
}
func (h *TestScheduleHandler) List(w http.ResponseWriter, r *http.Request) {
	u, ok := scheduleUser(r)
	if !ok {
		writeJSONError(w, 401, "unauthorized")
		return
	}
	x, e := h.schedules.List(r.Context(), u)
	if e != nil {
		h.fail(w, e)
		return
	}
	writeJSON(w, 200, map[string]any{"schedules": x})
}
func (h *TestScheduleHandler) Get(w http.ResponseWriter, r *http.Request) {
	u, ok := scheduleUser(r)
	if !ok {
		writeJSONError(w, 401, "unauthorized")
		return
	}
	x, e := h.schedules.Get(r.Context(), r.PathValue("id"), u)
	if e != nil {
		h.fail(w, e)
		return
	}
	writeJSON(w, 200, map[string]any{"schedule": x})
}
func (h *TestScheduleHandler) Update(w http.ResponseWriter, r *http.Request) {
	var in models.TestScheduleInput
	if e := decodeJSONBody(w, r, &in); e != nil {
		writeJSONError(w, 400, e.Error())
		return
	}
	u, ok := scheduleUser(r)
	if !ok {
		writeJSONError(w, 401, "unauthorized")
		return
	}
	x, e := h.schedules.Update(r.Context(), r.PathValue("id"), u, in)
	if e != nil {
		h.fail(w, e)
		return
	}
	writeJSON(w, 200, map[string]any{"schedule": x})
}
func (h *TestScheduleHandler) Pause(w http.ResponseWriter, r *http.Request)  { h.status(w, r, true) }
func (h *TestScheduleHandler) Resume(w http.ResponseWriter, r *http.Request) { h.status(w, r, false) }
func (h *TestScheduleHandler) status(w http.ResponseWriter, r *http.Request, pause bool) {
	u, ok := scheduleUser(r)
	if !ok {
		writeJSONError(w, 401, "unauthorized")
		return
	}
	var e error
	if pause {
		e = h.schedules.Pause(r.Context(), r.PathValue("id"), u)
	} else {
		e = h.schedules.Resume(r.Context(), r.PathValue("id"), u)
	}
	if e != nil {
		h.fail(w, e)
		return
	}
	writeJSON(w, 200, map[string]string{"status": map[bool]string{true: "PAUSED", false: "ENABLED"}[pause]})
}
func (h *TestScheduleHandler) Delete(w http.ResponseWriter, r *http.Request) {
	u, ok := scheduleUser(r)
	if !ok {
		writeJSONError(w, 401, "unauthorized")
		return
	}
	if e := h.schedules.Delete(r.Context(), r.PathValue("id"), u); e != nil {
		h.fail(w, e)
		return
	}
	writeJSON(w, 200, map[string]string{"status": "DELETED"})
}
func (h *TestScheduleHandler) History(w http.ResponseWriter, r *http.Request) {
	u, ok := scheduleUser(r)
	if !ok {
		writeJSONError(w, 401, "unauthorized")
		return
	}
	x, e := h.schedules.History(r.Context(), r.PathValue("id"), u)
	if e != nil {
		h.fail(w, e)
		return
	}
	writeJSON(w, 200, map[string]any{"executions": x})
}
func (h *TestScheduleHandler) fail(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, service.ErrForbidden):
		writeJSONError(w, 403, "forbidden")
	case errors.Is(e, repository.ErrTestScheduleNotFound):
		writeJSONError(w, 404, "schedule not found")
	case errors.Is(e, service.ErrTestConfigNotFound), errors.Is(e, service.ErrTestJobNotFound):
		writeJSONError(w, 404, e.Error())
	case errors.Is(e, service.ErrScheduleLimitExceeded):
		writeJSONError(w, 429, e.Error())
	case errors.Is(e, models.ErrInvalidSchedule):
		writeJSONError(w, 400, e.Error())
	default:
		writeJSONError(w, 500, "schedule request failed")
	}
}
func scheduleUser(r *http.Request) (string, bool) {
	i, ok := middleware.AuthIdentityFromContext(r.Context())
	return i.UserID, ok
}
