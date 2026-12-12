package server

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// ReviewScopePreviewer previews a review pass from the deterministic
// review stages only (service.ReviewPassService, LEG-1078): it starts no
// reviewer and records nothing.
type ReviewScopePreviewer interface {
	PreviewLoop(ctx context.Context, loopID, preset string) (*service.ReviewScopePreview, error)
	PreviewPR(ctx context.Context, repo string, number int, scope, preset string) (*service.ReviewScopePreview, error)
}

// SetReviewScope serves GET /api/review-loops/{loop}/scope and GET
// /api/review-scope: the review engine of this process.
func (s *Server) SetReviewScope(p ReviewScopePreviewer) { s.reviewScope = p }

// reviewLoopScopeHandler serves GET /api/review-loops/{loop}/scope
// [?preset=name]: the loop's next pass as it would start now.
func (s *Server) reviewLoopScopeHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.reviewScope == nil {
			s.writeError(w, http.StatusNotFound, "review passes are off on this Legato")
			return
		}
		preview, err := s.reviewScope.PreviewLoop(r.Context(), strings.TrimSpace(r.PathValue("loop")), r.URL.Query().Get("preset"))
		s.writeReviewScope(w, preview, err)
	}
}

// reviewScopeHandler serves GET /api/review-scope?repo=owner/name&pr=N
// [&scope=stack|pr][&preset=name]: a first pass of the pull request's
// stack (or of it alone), reviewed from a throwaway clone removed before
// the answer.
func (s *Server) reviewScopeHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		repo := q.Get("repo")
		pr, err := strconv.Atoi(q.Get("pr"))
		if err != nil {
			pr = 0
		}
		if err := service.CheckReviewLoopQuery(repo, pr); err != nil {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		scope := strings.TrimSpace(q.Get("scope"))
		if scope != "" && scope != service.ReviewScopeStack && scope != service.ReviewScopePR {
			s.writeError(w, http.StatusBadRequest, "scope is stack or pr")
			return
		}
		if s.reviewScope == nil {
			s.writeError(w, http.StatusNotFound, "review passes are off on this Legato")
			return
		}
		preview, err := s.reviewScope.PreviewPR(r.Context(), repo, pr, scope, q.Get("preset"))
		s.writeReviewScope(w, preview, err)
	}
}

// writeReviewScope answers with a preview, or why there is none.
func (s *Server) writeReviewScope(w http.ResponseWriter, preview *service.ReviewScopePreview, err error) {
	var refused *service.WorkflowStepError
	switch {
	case err == nil:
		s.writeJSON(w, http.StatusOK, preview)
	case errors.Is(err, store.ErrNotFound):
		s.writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, store.ErrReviewLoopClosed), errors.Is(err, service.ErrReviewPreviewBusy):
		s.writeError(w, http.StatusConflict, err.Error())
	case errors.As(err, &refused) && refused.Code != "":
		s.writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, service.ErrReviewPreviewUnavailable):
		s.writeError(w, http.StatusServiceUnavailable, err.Error())
	default:
		s.writeError(w, http.StatusBadGateway, err.Error())
	}
}
