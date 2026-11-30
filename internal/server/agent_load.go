package server

import (
	"context"
	"net/http"

	"github.com/cpave3/legato/internal/service"
)

// AgentLoadService reads how much the agents and the machine have on
// (service.AgentLoadService).
type AgentLoadService interface {
	Load(ctx context.Context) (service.AgentLoad, error)
}

// SetAgentLoadService serves /api/agents/load.
func (s *Server) SetAgentLoadService(svc AgentLoadService) { s.agentLoad = svc }

// agentLoadHandler serves GET /api/agents/load: the agents that work and
// those with background work, the machine's memory, load average and CPUs
// where they can be read, and the agents started lately by what started
// them. It is read only, and nothing is limited by it.
func (s *Server) agentLoadHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.agentLoad == nil {
			s.writeError(w, http.StatusServiceUnavailable, s.agentsUnavailable())
			return
		}
		load, err := s.agentLoad.Load(r.Context())
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, load)
	}
}
