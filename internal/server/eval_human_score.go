package server

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// HumanScorer sets the operator's human score (service.EvalScoring).
type HumanScorer interface {
	SetHumanScore(ctx context.Context, h service.HumanScore) (*store.EvalScore, error)
}

// SetHumanScorer enables PUT /api/workflow-runs/{run_id}/scores/human.
func (s *Server) SetHumanScorer(scorer HumanScorer) { s.humanScorer = scorer }

// maxHumanScoreBody bounds a human score's request.
const maxHumanScoreBody = 4 << 10

// workflowRunHumanScoreHandler serves PUT
// /api/workflow-runs/{run_id}/scores/human: the operator's choice for one
// human scorer of the run, {eval, scorer, step_path?, label}, made the
// current score, the earlier one kept (LEG-915). Its class is never, so the
// Reeve's token never reaches it and an integration's reaches only
// /api/integrations/: only the operator's web token sets a human score. The
// handler refuses both again, should the middleware ever let one through.
func (s *Server) workflowRunHumanScoreHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, reeve := ReeveCaller(r.Context()); reeve {
			s.writeError(w, http.StatusForbidden, "only the operator sets a human score")
			return
		}
		if _, integration := integrationFrom(r.Context()); integration {
			s.writeError(w, http.StatusForbidden, "only the operator sets a human score")
			return
		}
		if s.humanScorer == nil {
			s.writeError(w, http.StatusServiceUnavailable, "human scores are unavailable")
			return
		}
		var h service.HumanScore
		r.Body = io.NopCloser(io.LimitReader(r.Body, maxHumanScoreBody))
		if err := decodeJSON(r, &h); err != nil {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		h.RunID = r.PathValue("run_id")
		score, err := s.humanScorer.SetHumanScore(r.Context(), h)
		switch {
		case errors.Is(err, service.ErrTraceRunNotFound):
			s.writeError(w, http.StatusNotFound, err.Error())
		case errors.Is(err, service.ErrHumanScoreRefused):
			s.writeError(w, http.StatusBadRequest, err.Error())
		case err != nil:
			s.writeError(w, http.StatusInternalServerError, err.Error())
		default:
			s.writeJSON(w, http.StatusOK, score)
		}
	}
}
