package server

import (
	"context"
	"net/http"
	"time"

	"github.com/cpave3/legato/internal/service"
)

// KnowledgeHealthSource says how the knowledge base stands
// (service.KnowledgeService).
type KnowledgeHealthSource interface {
	HealthReport(ctx context.Context) (service.KnowledgeHealthReport, error)
}

// SetKnowledge lets Settings say whether the knowledge base works.
func (s *Server) SetKnowledge(k KnowledgeHealthSource) { s.knowledge = k }

// knowledgeHealthResponse is GET /api/knowledge/health. Its strings are ""
// when unset; only the scan's fields are null, before the first scan or
// while the root can be read. Later tickets add the sync's state here.
type knowledgeHealthResponse struct {
	Configured       bool       `json:"configured"`
	Driver           string     `json:"driver"`
	Vault            string     `json:"vault"`
	Folder           string     `json:"folder"`
	Root             string     `json:"root"`
	State            string     `json:"state"`
	Detail           string     `json:"detail"`
	LastScanAt       *time.Time `json:"last_scan_at"`
	PageCount        *int       `json:"page_count"`
	Conflicted       *int       `json:"conflicted"`
	UnavailableSince *time.Time `json:"unavailable_since"`
	Error            *string    `json:"error"`
}

// knowledgeHealthHandler serves GET /api/knowledge/health: the state
// probed now, and the last scan of the root as the database records it.
func (s *Server) knowledgeHealthHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.knowledge == nil {
			s.writeError(w, http.StatusServiceUnavailable, "this server has no knowledge service")
			return
		}
		h, err := s.knowledge.HealthReport(r.Context())
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, knowledgeHealthResponse{
			Configured: h.Configured, Driver: h.Driver, Vault: h.Vault, Folder: h.Folder, Root: h.Root,
			State: h.State, Detail: h.Detail,
			LastScanAt: h.LastScanAt, PageCount: h.PageCount, Conflicted: h.Conflicted,
			UnavailableSince: h.UnavailableSince, Error: h.ScanError,
		})
	}
}
