package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/service"
)

// EvalScoreReader is what the scores route reads: a run's live eval scores
// (service.EvalScoreReader).
type EvalScoreReader interface {
	RunScores(ctx context.Context, runID string) (*service.RunScores, error)
}

// SetEvalScoreReader enables GET /api/workflow-runs/{run_id}/scores.
func (s *Server) SetEvalScoreReader(scores EvalScoreReader) { s.evalScores = scores }

// workflowRunScoresHandler serves GET /api/workflow-runs/{run_id}/scores:
// every live score of the run, with its evidence, coverage and observed
// variant (LEG-934).
func (s *Server) workflowRunScoresHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.evalScores == nil {
			s.writeError(w, http.StatusServiceUnavailable, "eval scores are unavailable")
			return
		}
		scores, err := s.evalScores.RunScores(r.Context(), r.PathValue("run_id"))
		if errors.Is(err, service.ErrTraceRunNotFound) {
			s.writeError(w, http.StatusNotFound, err.Error())
			return
		}
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, scores)
	}
}

// StartEvalScoreEvents sends eval scores written in any process to the web
// UI as eval_scores_changed. A missed one is made up for when the scores are
// next fetched.
func (s *Server) StartEvalScoreEvents() {
	relayEvent(s, events.EventEvalScoresChanged, func(p events.EvalScoresChangedPayload) WSMessage {
		return WSMessage{Type: MsgEvalScoresChanged, RunIDs: p.RunIDs, Evals: p.Evals, Resync: p.Resync}
	})
}
