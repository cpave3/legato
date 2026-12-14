package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// EvalScorecards is what the scorecard and trials routes read
// (service.EvalScorecards).
type EvalScorecards interface {
	Scorecard(ctx context.Context, name string, filter service.EvalScorecardFilter) (*service.EvalScorecard, error)
	Trials(ctx context.Context, name string, limit int) ([]store.EvalTrial, error)
}

// SetEvalScorecards enables GET /api/evals/{name}/scorecard and GET
// /api/evals/{name}/trials.
func (s *Server) SetEvalScorecards(cards EvalScorecards) { s.evalScorecards = cards }

// evalTrialsShown is how many trials the trials route gives unless asked.
const evalTrialsShown = 50

// evalScorecardHandler serves GET /api/evals/{name}/scorecard (LEG-914):
// the eval's scores as observed variant × scorer, filtered by variant,
// agent_tool, tool_version, subject_digest (a digest, or newest), mode,
// stage and since (a local date or time, or RFC 3339).
func (s *Server) evalScorecardHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.evalScorecards == nil {
			s.writeError(w, http.StatusServiceUnavailable, "eval scorecards are unavailable")
			return
		}
		q := r.URL.Query()
		filter := service.EvalScorecardFilter{Variant: q.Get("variant"), AgentTool: q.Get("agent_tool"), ToolVersion: q.Get("tool_version"),
			SubjectDigest: q.Get("subject_digest"), Mode: q.Get("mode"), Stage: q.Get("stage")}
		if since := q.Get("since"); since != "" {
			at, err := service.ParseEvalTime(since, time.Local, false)
			if err != nil {
				s.writeError(w, http.StatusBadRequest, "since: "+err.Error())
				return
			}
			filter.Since = &at
		}
		card, err := s.evalScorecards.Scorecard(r.Context(), r.PathValue("name"), filter)
		switch {
		case errors.Is(err, service.ErrEvalNotFound):
			s.writeError(w, http.StatusNotFound, err.Error())
		case err != nil:
			s.writeError(w, http.StatusInternalServerError, err.Error())
		default:
			s.writeJSON(w, http.StatusOK, card)
		}
	}
}

// evalTrialsHandler serves GET /api/evals/{name}/trials: the eval's
// trials, the newest first (limit, 50 unless asked), each with its status
// and the reason it was skipped or not scored.
func (s *Server) evalTrialsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.evalScorecards == nil {
			s.writeError(w, http.StatusServiceUnavailable, "eval trials are unavailable")
			return
		}
		limit := evalTrialsShown
		if text := r.URL.Query().Get("limit"); text != "" {
			n, err := strconv.Atoi(text)
			if err != nil || n < 1 {
				s.writeError(w, http.StatusBadRequest, "limit is a positive number")
				return
			}
			limit = n
		}
		trials, err := s.evalScorecards.Trials(r.Context(), r.PathValue("name"), limit)
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if trials == nil {
			trials = []store.EvalTrial{}
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"trials": trials})
	}
}

// EvalMeets is a scorecard source that also answers whether a variant
// meets a bar (service.EvalScorecards.Meets).
type EvalMeets interface {
	Meets(ctx context.Context, eval, variant, toolVersion string, criteria service.MeetsCriteria) (*service.MeetsResult, error)
}

// evalMeetsHandler serves GET /api/evals/{name}/meets (LEG-924): whether
// variant (an observed label or an assigned name) meets min_n judged scores
// and a min_pass rate (0 to 1) on every scorer at the newest subject
// version, for tool_version when given. Read-only: nothing acts on it.
func (s *Server) evalMeetsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		meets, ok := s.evalScorecards.(EvalMeets)
		if !ok {
			s.writeError(w, http.StatusServiceUnavailable, "eval scorecards are unavailable")
			return
		}
		q := r.URL.Query()
		var criteria service.MeetsCriteria
		if text := q.Get("min_n"); text != "" {
			n, err := strconv.Atoi(text)
			if err != nil {
				s.writeError(w, http.StatusBadRequest, "min_n is a whole number")
				return
			}
			criteria.MinN = n
		}
		if text := q.Get("min_pass"); text != "" {
			rate, err := strconv.ParseFloat(text, 64)
			if err != nil {
				s.writeError(w, http.StatusBadRequest, "min_pass is a number from 0 to 1")
				return
			}
			criteria.MinPass = rate
		}
		result, err := meets.Meets(r.Context(), r.PathValue("name"), q.Get("variant"), q.Get("tool_version"), criteria)
		switch {
		case errors.Is(err, service.ErrMeetsCriteria):
			s.writeError(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, service.ErrEvalNotFound):
			s.writeError(w, http.StatusNotFound, err.Error())
		case err != nil:
			s.writeError(w, http.StatusInternalServerError, err.Error())
		default:
			s.writeJSON(w, http.StatusOK, result)
		}
	}
}
