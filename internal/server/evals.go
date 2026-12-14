package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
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

// EvalRescorer re-scores a live eval's runs over history
// (service.EvalScoring): what it will do, then doing it.
type EvalRescorer interface {
	PreviewRescore(ctx context.Context, req service.EvalRescoreRequest) (service.EvalRescorePlan, error)
	Rescore(ctx context.Context, req service.EvalRescoreRequest) (service.EvalRescoreResult, error)
}

// SetEvalRescorer enables POST /api/evals/{name}/rescore and its preview.
func (s *Server) SetEvalRescorer(rescorer EvalRescorer) { s.evalRescorer = rescorer }

// evalRescoreBody is a re-score's request as the routes take it; the eval
// is the path's.
type evalRescoreBody struct {
	Since       string `json:"since"`
	Until       string `json:"until"`
	Scorer      string `json:"scorer"`
	RetryErrors bool   `json:"retry_errors"`
	OverBudget  bool   `json:"over_budget"`
}

// evalRescoreHandler serves POST /api/evals/{name}/rescore/preview (the
// counts a re-score will make, as legato eval score prints them first) and
// POST /api/evals/{name}/rescore (the re-score, with what it wrote).
func (s *Server) evalRescoreHandler(preview bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.evalRescorer == nil {
			s.writeError(w, http.StatusServiceUnavailable, "re-scoring is unavailable")
			return
		}
		var body evalRescoreBody
		if r.ContentLength != 0 {
			if err := decodeJSON(r, &body); err != nil {
				s.writeError(w, http.StatusBadRequest, err.Error())
				return
			}
		}
		req := service.EvalRescoreRequest{Eval: r.PathValue("name"), Since: body.Since, Until: body.Until, Scorer: body.Scorer,
			RetryErrors: body.RetryErrors, OverBudget: body.OverBudget}
		var answer any
		var err error
		if preview {
			answer, err = s.evalRescorer.PreviewRescore(r.Context(), req)
		} else {
			answer, err = s.evalRescorer.Rescore(r.Context(), req)
		}
		switch {
		case errors.Is(err, service.ErrEvalNotFound):
			s.writeError(w, http.StatusNotFound, err.Error())
		case errors.Is(err, service.ErrEvalRescoreRequest):
			s.writeError(w, http.StatusBadRequest, err.Error())
		case err != nil:
			s.writeError(w, http.StatusInternalServerError, err.Error())
		default:
			s.writeJSON(w, http.StatusOK, answer)
		}
	}
}

// EvalRunner makes a pure eval's cells (service.EvalPure), which the
// process that serves the broker starts.
type EvalRunner interface {
	Run(ctx context.Context, name string, req service.EvalPureRunRequest) (service.EvalPureRun, error)
}

// SetEvalRunner enables POST /api/evals/{name}/run.
func (s *Server) SetEvalRunner(runner EvalRunner) { s.evalRunner = runner }

// evalRunHandler serves POST /api/evals/{name}/run: every case × variant ×
// repeat of a pure eval as a pending cell, which it answers with
// (LEG-927); and, with overBudget, POST /api/evals/{name}/run/over-budget,
// whose cells the eval's own trial and token caps do not hold (a risky
// route of its own, as `legato eval run --over-budget`).
func (s *Server) evalRunHandler(overBudget bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.evalRunner == nil {
			s.writeError(w, http.StatusServiceUnavailable, "running evals is unavailable")
			return
		}
		run, err := s.evalRunner.Run(r.Context(), r.PathValue("name"), service.EvalPureRunRequest{OverBudget: overBudget})
		switch {
		case errors.Is(err, service.ErrEvalNotFound):
			s.writeError(w, http.StatusNotFound, err.Error())
		case errors.Is(err, service.ErrEvalRunRequest):
			s.writeError(w, http.StatusBadRequest, err.Error())
		case err != nil:
			s.writeError(w, http.StatusInternalServerError, err.Error())
		default:
			s.writeJSON(w, http.StatusOK, run)
		}
	}
}

// EvalCanceller cancels an eval's pending and running trials
// (service.EvalPure.Cancel).
type EvalCanceller interface {
	Cancel(ctx context.Context, name string, req service.EvalCancelRequest) (service.EvalCancelResult, error)
}

// SetEvalCanceller enables POST /api/evals/{name}/cancel.
func (s *Server) SetEvalCanceller(canceller EvalCanceller) { s.evalCanceller = canceller }

// evalCancelHandler serves POST /api/evals/{name}/cancel: the eval's
// pending trials, or those its body names ({"trials": [...]}), skipped as
// cancelled, and its running ones' runs cancelled, each trial then
// unscored as cancelled. It answers what it did.
func (s *Server) evalCancelHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.evalCanceller == nil {
			s.writeError(w, http.StatusServiceUnavailable, "cancelling evals is unavailable")
			return
		}
		req, err := decodeEvalCancel(r)
		if err != nil {
			s.writeError(w, http.StatusBadRequest, "the body is not a cancel request: "+err.Error())
			return
		}
		result, err := s.evalCanceller.Cancel(r.Context(), r.PathValue("name"), req)
		switch {
		case errors.Is(err, service.ErrEvalNotFound):
			s.writeError(w, http.StatusNotFound, err.Error())
		case errors.Is(err, service.ErrEvalCancelRequest):
			s.writeError(w, http.StatusBadRequest, err.Error())
		case err != nil:
			s.writeError(w, http.StatusInternalServerError, err.Error())
		default:
			s.notifyCancelledRuns(result)
			s.writeJSON(w, http.StatusOK, result)
		}
	}
}

// decodeEvalCancel reads a cancel's body; an empty one cancels every
// pending and running trial.
func decodeEvalCancel(r *http.Request) (service.EvalCancelRequest, error) {
	var req service.EvalCancelRequest
	if r.Body == nil {
		return req, nil
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		return req, err
	}
	return req, nil
}

// notifyCancelledRuns tells the web UI of each run a cancel ended.
func (s *Server) notifyCancelledRuns(result service.EvalCancelResult) {
	for _, trial := range result.Cancelled {
		if trial.RunID != nil {
			s.NotifyWorkflowChanged(*trial.RunID, "")
		}
	}
}

// EvalReleaser releases an eval's trials its budget holds
// (service.EvalPure.Release).
type EvalReleaser interface {
	Release(ctx context.Context, name string, req service.EvalReleaseRequest) (service.EvalReleaseResult, error)
}

// SetEvalReleaser enables POST /api/evals/{name}/release.
func (s *Server) SetEvalReleaser(releaser EvalReleaser) { s.evalReleaser = releaser }

// evalReleaseHandler serves POST /api/evals/{name}/release: the eval's
// trials a budget holds, or those its body names ({"trials": [...]}),
// marked over budget and queued again, so the starter asks again with the
// eval's own caps lifted. It answers what it did.
func (s *Server) evalReleaseHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.evalReleaser == nil {
			s.writeError(w, http.StatusServiceUnavailable, "releasing eval trials is unavailable")
			return
		}
		var req service.EvalReleaseRequest
		if r.Body != nil {
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
				s.writeError(w, http.StatusBadRequest, "the body is not a release request: "+err.Error())
				return
			}
		}
		result, err := s.evalReleaser.Release(r.Context(), r.PathValue("name"), req)
		switch {
		case errors.Is(err, service.ErrEvalNotFound):
			s.writeError(w, http.StatusNotFound, err.Error())
		case errors.Is(err, service.ErrEvalReleaseRequest):
			s.writeError(w, http.StatusBadRequest, err.Error())
		case err != nil:
			s.writeError(w, http.StatusInternalServerError, err.Error())
		default:
			s.writeJSON(w, http.StatusOK, result)
		}
	}
}
