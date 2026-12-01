package server

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"slices"

	"github.com/cpave3/legato/internal/service"
)

// AgentGraphService gives what the web UI's graph of agents needs beyond the
// agent list (service.AgentGraphService).
type AgentGraphService interface {
	Graph(ctx context.Context) (service.AgentGraph, error)
}

// SetAgentGraphService serves /api/agents/graph.
func (s *Server) SetAgentGraphService(svc AgentGraphService) { s.agentGraph = svc }

// agentGraphHandler serves GET /api/agents/graph: each running agent's
// repository, worktree, badges and places in active workflow runs, the
// runs, and the links between agents that only Legato's records show
// (recent peer messages, review runs, the Reeve's watches). Without the
// service there are none.
func (s *Server) agentGraphHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		graph := service.AgentGraph{Agents: map[string]service.AgentGraphPlace{}, Links: []service.AgentLink{}, PeerWindowSeconds: int(service.PeerMessageWindow.Seconds()),
			Runs: map[string]service.AgentGraphRun{}}
		if s.agentGraph != nil {
			found, err := s.agentGraph.Graph(r.Context())
			if err != nil {
				s.writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			graph = s.showGraphRuns(r.Context(), found)
		}
		s.writeJSON(w, http.StatusOK, graph)
	}
}

// showGraphRuns has the graph's runs need the operator as every other answer
// has them (showRuns).
func (s *Server) showGraphRuns(ctx context.Context, graph service.AgentGraph) service.AgentGraph {
	runs := make(map[string]service.AgentGraphRun, len(graph.Runs))
	work := s.runWork(ctx, slices.Collect(maps.Keys(graph.Runs))...)
	for id, run := range graph.Runs {
		run.NeedsAttention, run.AttentionReason, run.AttentionLastKnown = work[id].NeedsYou()
		runs[id] = run
	}
	graph.Runs = runs
	for _, place := range graph.Agents {
		slices.SortStableFunc(place.Workflows, func(a, b service.AgentWorkflowPlace) int {
			return cmp.Compare(askRank(runs[a.RunID]), askRank(runs[b.RunID]))
		})
	}
	return graph
}

// askRank puts a run that needs the operator for sure first, then one that
// may; the rest stand as they are, the newest first.
func askRank(run service.AgentGraphRun) int {
	switch {
	case !run.NeedsAttention:
		return 2
	case run.AttentionLastKnown:
		return 1
	}
	return 0
}
