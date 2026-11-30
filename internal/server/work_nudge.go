package server

import (
	"errors"
	"net/http"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// workNudgeHandler serves POST /api/work-items/{task_id}/nudge, which does
// the one thing that fits a stalled work item.
func (s *Server) workNudgeHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.workItems == nil {
			s.writeError(w, http.StatusServiceUnavailable, "work items unavailable")
			return
		}
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		nudged, err := s.workItems.Nudge(r.Context(), workCaller(r), r.PathValue("task_id"))
		if err != nil {
			s.writeError(w, nudgeStatus(err), err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, nudged)
	}
}

// nudgeStatus is the HTTP status of a nudge that was not made.
func nudgeStatus(err error) int {
	switch {
	case errors.Is(err, service.ErrNudgeNotAllowed):
		return http.StatusForbidden
	case errors.Is(err, service.ErrNothingToNudge), errors.Is(err, service.ErrNudgeSoon), errors.Is(err, service.ErrTaskAway):
		return http.StatusConflict
	case errors.Is(err, service.ErrNudgeFailed), errors.Is(err, service.ErrNudgeElsewhere):
		return http.StatusBadGateway
	case errors.Is(err, store.ErrNotFound):
		return http.StatusNotFound
	}
	return http.StatusInternalServerError
}
