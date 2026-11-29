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
}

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
