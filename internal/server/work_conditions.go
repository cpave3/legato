package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// maxConditionBody bounds what declares a condition.
const maxConditionBody = 8 << 10

// workCaller is who a request declares or clears as: the Reeve with its own
// token, else the operator.
func workCaller(r *http.Request) service.WorkCaller {
	if reeve, ok := ReeveCaller(r.Context()); ok {
		return service.WorkCaller{Kind: service.WorkFromReeve, Name: reeve.TaskID}
	}
	return service.OperatorCaller()
}

// workConditionsHandler serves POST /api/work-items/{task_id}/conditions
// {on, reason}, which declares what a work item waits for, and DELETE with
// ?on=, which clears it.
func (s *Server) workConditionsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.workItems == nil {
			s.writeError(w, http.StatusServiceUnavailable, "work items unavailable")
			return
		}
		switch r.Method {
		case http.MethodPost:
			s.declareCondition(w, r)
		case http.MethodDelete:
			on := strings.TrimSpace(r.URL.Query().Get("on"))
			if on == "" {
				s.writeError(w, http.StatusBadRequest, "give the condition to clear as ?on=, or its number in the address")
				return
			}
			s.conditionCleared(w, s.workItems.ClearConditionOn(r.Context(), workCaller(r), r.PathValue("task_id"), on))
		default:
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	}
}

func (s *Server) declareCondition(w http.ResponseWriter, r *http.Request) {
	var in struct {
		On     string `json:"on"`
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxConditionBody)).Decode(&in); err != nil {
		s.writeError(w, http.StatusBadRequest, `give {"on": "merged:owner/name#12", "reason": "…"}`)
		return
	}
	declared, err := s.workItems.DeclareCondition(r.Context(), workCaller(r), r.PathValue("task_id"), in.On, in.Reason)
	if err != nil {
		s.writeError(w, conditionStatus(err), err.Error())
		return
	}
	s.writeJSON(w, http.StatusCreated, declared)
}

// workConditionHandler serves DELETE
// /api/work-items/{task_id}/conditions/{id}.
func (s *Server) workConditionHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case s.workItems == nil:
			s.writeError(w, http.StatusServiceUnavailable, "work items unavailable")
			return
		case r.Method != http.MethodDelete:
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			s.writeError(w, http.StatusNotFound, fmt.Sprintf("no condition %q", r.PathValue("id")))
			return
		}
		s.conditionCleared(w, s.workItems.ClearCondition(r.Context(), workCaller(r), r.PathValue("task_id"), id))
	}
}

func (s *Server) conditionCleared(w http.ResponseWriter, err error) {
	if err != nil {
		s.writeError(w, conditionStatus(err), err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// conditionStatus is the HTTP status of a condition that was refused.
func conditionStatus(err error) int {
	switch {
	case errors.Is(err, service.ErrConditionInvalid):
		return http.StatusBadRequest
	case errors.Is(err, service.ErrConditionNotAllowed):
		return http.StatusForbidden
	case errors.Is(err, service.ErrConditionMet), errors.Is(err, service.ErrConditionCycle), errors.Is(err, service.ErrTaskAway):
		return http.StatusConflict
	case errors.Is(err, store.ErrNotFound):
		return http.StatusNotFound
	}
	return http.StatusInternalServerError
}
