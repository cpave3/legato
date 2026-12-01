package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// workParkHandler serves POST /api/work-items/{task_id}/park: without
// confirm, what parking it stops; with the word that came with that, it does.
func (s *Server) workParkHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.workItems == nil {
			s.writeError(w, http.StatusServiceUnavailable, "work items unavailable")
			return
		}
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		var in struct {
			Reason  string `json:"reason"`
			Confirm string `json:"confirm"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil {
			s.writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
		park, err := s.workItems.Park(r.Context(), workCaller(r), r.PathValue("task_id"), in.Reason, in.Confirm)
		if err != nil {
			s.writeError(w, parkStatus(err), err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, park)
	}
}

// parkStatus is the HTTP status of a park that was not made.
func parkStatus(err error) int {
	switch {
	case errors.Is(err, service.ErrParkInvalid):
		return http.StatusBadRequest
	case errors.Is(err, service.ErrParkNotAllowed):
		return http.StatusForbidden
	case errors.Is(err, service.ErrParkFailed):
		return http.StatusBadGateway
	case errors.Is(err, service.ErrParkChanged), errors.Is(err, service.ErrTaskAway):
		return http.StatusConflict
	case errors.Is(err, store.ErrNotFound):
		return http.StatusNotFound
	}
	return http.StatusInternalServerError
}

// workMeasuresHandler serves GET /api/work-items/measures?days=7: how well
// Needs you did.
func (s *Server) workMeasuresHandler() http.HandlerFunc {
	return s.workItemsRead(func(r *http.Request) (any, error) {
		days := service.WorkMeasureDays
		if n, err := strconv.Atoi(r.URL.Query().Get("days")); err == nil && n > 0 {
			days = min(n, service.WorkMeasureDaysMost)
		}
		return s.workItems.Measures(r.Context(), days)
	})
}
