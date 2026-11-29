package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// ReviewBriefService reads review briefs and records what the operator did
// with their items (review brief 2/3). The review service implements it.
type ReviewBriefService interface {
	ReviewBrief(ctx context.Context, briefID string) (*service.ReviewBriefView, error)
	SetBriefItemOutcome(ctx context.Context, briefID, itemID, outcome, note string) (*service.ReviewBriefView, error)
	ReviewBriefMarkdown(ctx context.Context, briefID string) (string, error)
	ReviewBriefOutcomeCounts(ctx context.Context, since string) ([]store.ReviewBriefOutcomeCount, error)
}

// ReviewBriefPoster posts a brief to its pull requests as the reviewer App
// (the review engine, ReviewPassService.PostBrief).
type ReviewBriefPoster interface {
	PostBrief(ctx context.Context, briefID string) ([]store.ReviewBriefPost, error)
}

// SetReviewBriefPoster gives the server the review engine, for Post to PR.
func (s *Server) SetReviewBriefPoster(poster ReviewBriefPoster) { s.briefPoster = poster }

func (s *Server) reviewBriefs(w http.ResponseWriter) (ReviewBriefService, bool) {
	briefs, ok := s.reviews.(ReviewBriefService)
	if !ok || s.reviews == nil {
		s.writeError(w, http.StatusServiceUnavailable, "review briefs not available")
		return nil, false
	}
	return briefs, true
}

func (s *Server) writeBriefError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.writeError(w, http.StatusNotFound, "review brief or item not found")
	case errors.Is(err, service.ErrBriefOutcome):
		s.writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, service.ErrBriefPostUnavailable):
		s.writeError(w, http.StatusConflict, err.Error())
	default:
		s.writeError(w, http.StatusInternalServerError, err.Error())
	}
}

// reviewBriefHandler is GET /api/review-briefs/{brief_id}: a brief with its
// items.
func (s *Server) reviewBriefHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		briefs, ok := s.reviewBriefs(w)
		if !ok {
			return
		}
		brief, err := briefs.ReviewBrief(r.Context(), r.PathValue("brief_id"))
		if err != nil {
			s.writeBriefError(w, err)
			return
		}
		s.writeJSON(w, http.StatusOK, brief)
	}
}

// reviewBriefOutcomeHandler is POST
// /api/review-briefs/{brief_id}/items/{item_id}/outcome with {outcome,
// note}: what the operator did with an item. It answers with the brief.
func (s *Server) reviewBriefOutcomeHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		briefs, ok := s.reviewBriefs(w)
		if !ok {
			return
		}
		var req struct {
			Outcome string `json:"outcome"`
			Note    string `json:"note"`
		}
		if err := decodeJSON(r, &req); err != nil {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		brief, err := briefs.SetBriefItemOutcome(r.Context(), r.PathValue("brief_id"), r.PathValue("item_id"), req.Outcome, req.Note)
		if err != nil {
			s.writeBriefError(w, err)
			return
		}
		s.writeJSON(w, http.StatusOK, brief)
	}
}

// reviewBriefPostHandler is POST /api/review-briefs/{brief_id}/post: the
// brief posted to its pull requests, or the comments an earlier post made
// updated. It answers with each pull request's comment.
func (s *Server) reviewBriefPostHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.briefPoster == nil {
			s.writeError(w, http.StatusServiceUnavailable, "this Legato does not run the review engine, which posts briefs")
			return
		}
		posts, err := s.briefPoster.PostBrief(r.Context(), r.PathValue("brief_id"))
		if err != nil {
			s.writeBriefError(w, err)
			return
		}
		type posted struct {
			PR        int    `json:"pr"`
			CommentID int64  `json:"comment_id"`
			PostedAt  string `json:"posted_at"`
		}
		out := []posted{}
		for _, p := range posts {
			out = append(out, posted{PR: p.PR, CommentID: p.CommentID, PostedAt: p.PostedAt})
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"posts": out})
	}
}

// reviewBriefMarkdownHandler is GET /api/review-briefs/{brief_id}/markdown:
// the brief as Markdown, the review handoff packet's export.
func (s *Server) reviewBriefMarkdownHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		briefs, ok := s.reviewBriefs(w)
		if !ok {
			return
		}
		text, err := briefs.ReviewBriefMarkdown(r.Context(), r.PathValue("brief_id"))
		if err != nil {
			s.writeBriefError(w, err)
			return
		}
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		_, _ = w.Write([]byte(text))
	}
}

// reviewBriefOutcomesHandler is GET /api/reports/brief-outcomes?since=: the
// brief items by kind and outcome.
func (s *Server) reviewBriefOutcomesHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		briefs, ok := s.reviewBriefs(w)
		if !ok {
			return
		}
		counts, err := briefs.ReviewBriefOutcomeCounts(r.Context(), r.URL.Query().Get("since"))
		if err != nil {
			s.writeBriefError(w, err)
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"counts": counts})
	}
}
