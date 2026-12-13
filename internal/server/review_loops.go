package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/cpave3/legato/internal/service"
)

// ReviewLoopLookup finds the loop that holds a pull request
// (service.ReviewLoopLookup).
type ReviewLoopLookup interface {
	ActiveReviewLoop(ctx context.Context, repo string, pr int) (*service.FoundReviewLoop, error)
}

// ReviewStewardStates says whether a review loop's steward watches a pull
// request: "stewarding", "held" or "" (service.ReviewLoopLookup). A lookup
// that has it gives the board's PR rows their steward chip.
type ReviewStewardStates interface {
	StewardState(ctx context.Context, repo string, pr int) string
}

// SetReviewLoops serves GET /api/review-loops.
func (s *Server) SetReviewLoops(lookup ReviewLoopLookup) { s.reviewLoops = lookup }

// ReviewAuthors derives a review's agent_author (service.ReviewAuthors).
type ReviewAuthors interface {
	AgentAuthor(ctx context.Context, repo string, pr int) bool
}

// SetReviewAuthors says, in GET /api/review-loops for a pull request no loop
// holds, whether a review started on it treats it as an agent's.
func (s *Server) SetReviewAuthors(authors ReviewAuthors) { s.reviewAuthors = authors }

// reviewLoopsHandler serves GET /api/review-loops?repo=<owner/name>&pr=<n>:
// {loop: {...}} for the loop that holds the pull request, whichever caller
// opened it, or {loop: null, agent_author} (spec LEG-559 § API contract).
// A launcher reads it to open a running loop instead of starting another,
// and otherwise to start review-loop with agent_author: true only when
// Legato's author App opened the pull request (D8). A missing or invalid
// parameter is a 400; a server not given the lookup finds none.
func (s *Server) reviewLoopsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		repo, raw := r.URL.Query().Get("repo"), r.URL.Query().Get("pr")
		pr, err := strconv.Atoi(raw)
		if err != nil {
			pr = 0
		}
		if err := service.CheckReviewLoopQuery(repo, pr); err != nil {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		var loop *service.FoundReviewLoop
		if s.reviewLoops != nil {
			loop, err = s.reviewLoops.ActiveReviewLoop(r.Context(), repo, pr)
			switch {
			case errors.Is(err, service.ErrBadReviewLoopQuery):
				s.writeError(w, http.StatusBadRequest, err.Error())
				return
			case err != nil:
				s.writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
		}
		if loop != nil {
			s.writeJSON(w, http.StatusOK, map[string]any{"loop": loop})
			return
		}
		agent := s.reviewAuthors != nil && s.reviewAuthors.AgentAuthor(r.Context(), repo, pr)
		s.writeJSON(w, http.StatusOK, map[string]any{"loop": nil, "agent_author": agent})
	}
}

// ReviewPassReader reads what a loop's pass was given: its manifest and prompt
// (service.ReviewLoopLookup.PassGiven).
type ReviewPassReader interface {
	PassGiven(ctx context.Context, loopID string, pass int) (*service.ReviewPassGiven, error)
}

// SetReviewPassReader serves GET /api/review-loops/{loop}/passes/{n}.
func (s *Server) SetReviewPassReader(passes ReviewPassReader) { s.reviewPassReader = passes }

// reviewPassHandler serves GET /api/review-loops/{loop}/passes/{n}: the
// pass with its manifest and the prompt its reviewer was given (LEG-1076).
// A pass that is not a positive number is a 400; a loop or pass that is not
// there, or a server without review passes, a 404.
func (s *Server) reviewPassHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		loop := strings.TrimSpace(r.PathValue("loop"))
		pass, err := strconv.Atoi(r.PathValue("n"))
		if err != nil || pass <= 0 || loop == "" {
			s.writeError(w, http.StatusBadRequest, "a pass is named by its loop and a pass number from 1")
			return
		}
		if s.reviewPassReader == nil {
			s.writeError(w, http.StatusNotFound, "review passes are off on this Legato")
			return
		}
		given, err := s.reviewPassReader.PassGiven(r.Context(), loop, pass)
		switch {
		case errors.Is(err, service.ErrReviewPassNotFound):
			s.writeError(w, http.StatusNotFound, err.Error())
			return
		case err != nil:
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, given)
	}
}

// ReviewShadowReader reads a loop's passes with its shadow reviews beside
// them (service.ReviewLoopLookup.ShadowReviews).
type ReviewShadowReader interface {
	ShadowReviews(ctx context.Context, loopID string) (*service.ReviewShadowComparison, error)
}

// SetReviewShadowReader serves GET /api/review-loops/{loop}/shadows.
func (s *Server) SetReviewShadowReader(shadows ReviewShadowReader) { s.reviewShadowReader = shadows }

// reviewShadowsHandler serves GET /api/review-loops/{loop}/shadows: each
// pass of the loop with the real review and its shadow passes side by side
// (LEG-1094). A loop that is not there, or a server without review passes,
// is a 404.
func (s *Server) reviewShadowsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		loop := strings.TrimSpace(r.PathValue("loop"))
		if s.reviewShadowReader == nil || loop == "" {
			s.writeError(w, http.StatusNotFound, "review passes are off on this Legato")
			return
		}
		shadows, err := s.reviewShadowReader.ShadowReviews(r.Context(), loop)
		switch {
		case errors.Is(err, service.ErrReviewPassNotFound):
			s.writeError(w, http.StatusNotFound, err.Error())
			return
		case err != nil:
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, shadows)
	}
}
