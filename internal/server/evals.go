package server

import (
	"context"
	"errors"
	"net/http"

	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/service"
)

// EvalService is what the eval routes read: every eval file, valid or not,
// and one by name (service.EvalService).
type EvalService interface {
	List(context.Context) []workflowengine.LoadedEval
	Get(context.Context, string) (workflowengine.LoadedEval, error)
}

// SetEvalService enables GET /api/evals and GET /api/evals/{name}.
func (s *Server) SetEvalService(evals EvalService) { s.evals = evals }

// evalDetail is one eval as GET /api/evals/{name} gives it: its summary,
// its whole definition, every diagnostic and its digests.
type evalDetail struct {
	service.EvalSummary
	Definition    *workflowengine.Eval        `json:"definition,omitempty"`
	Diagnostics   []workflowengine.Diagnostic `json:"diagnostics"`
	ScorerDigests map[string]string           `json:"scorer_digests,omitempty"`
}

// evalsHandler serves GET /api/evals: every eval, valid or not, with its
// errors and warnings.
func (s *Server) evalsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.evals == nil {
			s.writeError(w, http.StatusServiceUnavailable, "evals are unavailable")
			return
		}
		loaded := s.evals.List(r.Context())
		summaries := make([]service.EvalSummary, 0, len(loaded))
		for _, l := range loaded {
			summaries = append(summaries, service.SummarizeEval(l))
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"evals": summaries})
	}
}

// evalHandler serves GET /api/evals/{name}.
func (s *Server) evalHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.evals == nil {
			s.writeError(w, http.StatusServiceUnavailable, "evals are unavailable")
			return
		}
		loaded, err := s.evals.Get(r.Context(), r.PathValue("name"))
		if errors.Is(err, service.ErrEvalNotFound) {
			s.writeError(w, http.StatusNotFound, err.Error())
			return
		}
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, evalDetail{EvalSummary: service.SummarizeEval(loaded), Definition: loaded.Eval, Diagnostics: loaded.Diagnostics, ScorerDigests: loaded.ScorerDigests})
	}
}

// SetEvalJudges enables GET /api/eval-judges: the agent tools whose
// adapters report the Judge capability, each with its blindness, which the
// web UI's judge picker lists (LEG-931).
func (s *Server) SetEvalJudges(judges func() []service.JudgeTool) { s.evalJudges = judges }

// evalJudgesHandler serves GET /api/eval-judges.
func (s *Server) evalJudgesHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.evalJudges == nil {
			s.writeError(w, http.StatusServiceUnavailable, "eval judges are unavailable")
			return
		}
		judges := s.evalJudges()
		if judges == nil {
			judges = []service.JudgeTool{}
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"judges": judges})
	}
}
