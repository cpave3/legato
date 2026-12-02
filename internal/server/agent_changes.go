package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/cpave3/legato/internal/service"
)

// AgentChangesService reads what an agent's work has changed.
type AgentChangesService interface {
	Changes(ctx context.Context, taskID string, from service.ChangesFrom) (*service.AgentChanges, error)
}

// SetAgentChangesService enables GET /api/agents/{task_id}/changes.
func (s *Server) SetAgentChangesService(changes AgentChangesService) {
	s.agentChanges = changes
}

// agentChangesHandler serves GET /api/agents/{task_id}/changes?from=base|start:
// the files the agent's work changed, committed and not, with the commits
// since. An agent whose changes cannot be read answers 200 with unavailable,
// which says why: the web UI asks for every agent it shows.
func (s *Server) agentChangesHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.agentChanges == nil {
			s.writeError(w, http.StatusServiceUnavailable, "agent changes are unavailable")
			return
		}
		changes, err := s.agentChanges.Changes(r.Context(), r.PathValue("task_id"), service.ChangesFrom(r.URL.Query().Get("from")))
		switch {
		case errors.Is(err, service.ErrBadChangesFrom):
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		case err != nil:
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		s.writeJSON(w, http.StatusOK, changes)
	}
}
