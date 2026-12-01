package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// workActHandler serves POST /api/work-items/{task_id}/act: a press of a
// decision's button, which reads what the decision rests on again first. One
// that no longer holds is 409 with the item as it is. It takes no address:
// where a decision opens is the decision's alone.
func (s *Server) workActHandler() http.HandlerFunc {
	return s.workAct(http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
		var act service.WorkAct
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&act); err != nil {
			s.writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		acted, err := s.workItems.Act(r.Context(), workCaller(r), r.PathValue("task_id"), act)
		var moved *service.WorkActMoved
		switch {
		case errors.As(err, &moved):
			s.writeJSON(w, http.StatusConflict, map[string]any{"error": moved.Why, "item": moved.Item})
		case err != nil:
			s.writeError(w, actStatus(err), err.Error())
		default:
			s.writeJSON(w, http.StatusOK, acted)
		}
	})
}

// workUnactHandler serves DELETE /api/work-items/{task_id}/act/{id}, which
// takes a press back whose choice could not be made.
func (s *Server) workUnactHandler() http.HandlerFunc {
	return s.workAct(http.MethodDelete, func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			s.writeError(w, http.StatusBadRequest, "no such act")
			return
		}
		if err := s.workItems.Unact(r.Context(), workCaller(r), r.PathValue("task_id"), id); err != nil {
			s.writeError(w, actStatus(err), err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
}

func (s *Server) workAct(method string, handle http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case s.workItems == nil:
			s.writeError(w, http.StatusServiceUnavailable, "work items unavailable")
		case r.Method != method:
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		default:
			handle(w, r)
		}
	}
}

// actStatus is the HTTP status of an act that was refused.
func actStatus(err error) int {
	switch {
	case errors.Is(err, service.ErrActInvalid):
		return http.StatusBadRequest
	case errors.Is(err, service.ErrActNotAllowed):
		return http.StatusForbidden
	case errors.Is(err, service.ErrActSource):
		return http.StatusBadGateway
	case errors.Is(err, store.ErrNotFound):
		return http.StatusNotFound
	}
	return http.StatusInternalServerError
}
