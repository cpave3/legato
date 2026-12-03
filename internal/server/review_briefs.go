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
	case errors.Is(err, service.ErrBriefPostUnavailable), errors.Is(err, service.ErrBriefStale):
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

// ReviewBriefQueueService serves a review loop's brief as a review queue
// entry of its own, for a task with no ready tour (sn1xq0e4). The review
// service implements it.
type ReviewBriefQueueService interface {
	BriefEntry(ctx context.Context, loopID string) (*service.ReviewBriefEntryView, error)
	BriefDiff(ctx context.Context, loopID string) ([]service.ReviewBriefLayerDiff, error)
	CompleteBrief(ctx context.Context, loopID, confirmed string) error
	RemoveBriefs(ctx context.Context, loopIDs []string) (int, error)
	RestoreBriefs(ctx context.Context, loopIDs []string) (int, error)
}

func (s *Server) reviewBriefQueue(w http.ResponseWriter) (ReviewBriefQueueService, bool) {
	briefs, ok := s.reviews.(ReviewBriefQueueService)
	if !ok || s.reviews == nil {
		s.writeError(w, http.StatusServiceUnavailable, "review briefs not available")
		return nil, false
	}
	return briefs, true
}

// reviewBriefEntryHandler is GET /api/review/briefs/{loop_id}: a review
// loop's brief entry, its newest ready brief with its loop and pull
// requests.
func (s *Server) reviewBriefEntryHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		briefs, ok := s.reviewBriefQueue(w)
		if !ok {
			return
		}
		entry, err := briefs.BriefEntry(r.Context(), r.PathValue("loop_id"))
		if err != nil {
			s.writeBriefError(w, err)
			return
		}
		s.writeJSON(w, http.StatusOK, entry)
	}
}

// reviewBriefDiffHandler is GET /api/review/briefs/{loop_id}/diff: what
// the loop's pull requests change at the brief's heads, per pull request.
func (s *Server) reviewBriefDiffHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		briefs, ok := s.reviewBriefQueue(w)
		if !ok {
			return
		}
		layers, err := briefs.BriefDiff(r.Context(), r.PathValue("loop_id"))
		if errors.Is(err, service.ErrBriefDiffUnavailable) {
			s.writeError(w, http.StatusConflict, err.Error())
			return
		}
		if err != nil {
			s.writeBriefError(w, err)
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"layers": layers})
	}
}

// reviewBriefCompleteHandler is POST /api/review/briefs/{loop_id}/complete:
// the loop's brief entry taken out of the review queue. With items still
// open it answers 409 {error, brief_id, open_items} and changes nothing,
// unless {acknowledge_open} names that brief: then each open item is
// acknowledged with it.
func (s *Server) reviewBriefCompleteHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		briefs, ok := s.reviewBriefQueue(w)
		if !ok {
			return
		}
		var req struct {
			AcknowledgeOpen string `json:"acknowledge_open"`
		}
		if r.ContentLength != 0 {
			if err := decodeJSON(r, &req); err != nil {
				s.writeError(w, http.StatusBadRequest, err.Error())
				return
			}
		}
		err := briefs.CompleteBrief(r.Context(), r.PathValue("loop_id"), req.AcknowledgeOpen)
		var open *service.BriefItemsOpenError
		if errors.As(err, &open) {
			s.writeJSON(w, http.StatusConflict, map[string]any{"error": open.Error(), "brief_id": open.BriefID, "open_items": open.Count})
			return
		}
		if err != nil {
			s.writeBriefError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// reviewBriefBulkRemoveHandler is POST /api/review/briefs/bulk-remove with
// {loop_ids}: brief entries taken out of the review queue; the briefs and
// their loops stay.
func (s *Server) reviewBriefBulkRemoveHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		briefs, ok := s.reviewBriefQueue(w)
		if !ok {
			return
		}
		var req struct {
			LoopIDs []string `json:"loop_ids"`
		}
		if err := decodeJSON(r, &req); err != nil {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if len(req.LoopIDs) == 0 {
			s.writeError(w, http.StatusBadRequest, "loop_ids is required")
			return
		}
		removed, err := briefs.RemoveBriefs(r.Context(), req.LoopIDs)
		if err != nil {
			s.writeBriefError(w, err)
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"removed": removed})
	}
}

// reviewBriefBulkRestoreHandler is POST /api/review/briefs/bulk-restore
// with {loop_ids}: brief entries put back in the review queue, the undo of
// complete and bulk-remove (LEG-778). Items complete acknowledged stay
// acknowledged.
func (s *Server) reviewBriefBulkRestoreHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		briefs, ok := s.reviewBriefQueue(w)
		if !ok {
			return
		}
		var req struct {
			LoopIDs []string `json:"loop_ids"`
		}
		if err := decodeJSON(r, &req); err != nil {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if len(req.LoopIDs) == 0 {
			s.writeError(w, http.StatusBadRequest, "loop_ids is required")
			return
		}
		restored, err := briefs.RestoreBriefs(r.Context(), req.LoopIDs)
		if err != nil {
			s.writeBriefError(w, err)
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"restored": restored})
	}
}
