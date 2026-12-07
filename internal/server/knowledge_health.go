package server

import (
	"context"
	"net/http"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// KnowledgeHealthSource says how the knowledge base stands
// (service.KnowledgeService).
type KnowledgeHealthSource interface {
	HealthReport(ctx context.Context) (service.KnowledgeHealthReport, error)
	RetrySync(ctx context.Context) error
}

// SetKnowledge lets Settings say whether the knowledge base works, and ask
// Obsidian Sync to try again.
func (s *Server) SetKnowledge(k KnowledgeHealthSource) { s.knowledge = k }

// knowledgeHealthResponse is GET /api/knowledge/health. Its strings are ""
// when unset; only the scan's fields are null, before the first scan or
// while the root can be read. Sync is Obsidian Sync, run by Legato.
type knowledgeHealthResponse struct {
	Configured       bool                  `json:"configured"`
	Driver           string                `json:"driver"`
	Vault            string                `json:"vault"`
	Folder           string                `json:"folder"`
	Root             string                `json:"root"`
	State            string                `json:"state"`
	Detail           string                `json:"detail"`
	LastScanAt       *time.Time            `json:"last_scan_at"`
	PageCount        *int                  `json:"page_count"`
	Conflicted       *int                  `json:"conflicted"`
	UnavailableSince *time.Time            `json:"unavailable_since"`
	Error            *string               `json:"error"`
	Sync             knowledgeSyncResponse `json:"sync"`
}

// knowledgeSyncResponse is how Obsidian Sync stands (LEG-848); its times
// are null until set. RetryOffered says whether to offer Try again.
// LEG-849: Vault is the vault as typed, which Confirm saves; Duplicate is
// another sync found, or null; NeedsConfirmation says whether to ask the
// operator to confirm the desktop app, naming Known (empty otherwise).
type knowledgeSyncResponse struct {
	Enabled           bool                          `json:"enabled"`
	State             string                        `json:"state"`
	Detail            string                        `json:"detail"`
	Since             *time.Time                    `json:"since"`
	LastSyncedAt      *time.Time                    `json:"last_synced_at"`
	RetryOffered      bool                          `json:"retry_offered"`
	Vault             string                        `json:"vault"`
	Duplicate         *store.KnowledgeSyncDuplicate `json:"duplicate"`
	NeedsConfirmation bool                          `json:"needs_confirmation"`
	Known             []knowledgeSyncKnownResponse  `json:"known"`
}

// knowledgeSyncKnownResponse is an install of the Obsidian app that knows a
// vault overlapping Legato's: path is the vault as it lists it, or its
// config folder when error says its vaults cannot be read.
type knowledgeSyncKnownResponse struct {
	Kind         string `json:"kind"`
	Path         string `json:"path"`
	Unresolvable bool   `json:"unresolvable"`
	Error        string `json:"error"`
}

func knowledgeSyncResponseOf(r service.KnowledgeSyncReport) knowledgeSyncResponse {
	known := make([]knowledgeSyncKnownResponse, 0, len(r.Known))
	for _, k := range r.Known {
		known = append(known, knowledgeSyncKnownResponse{Kind: k.Kind, Path: k.Path, Unresolvable: k.Unresolvable, Error: k.Err})
	}
	return knowledgeSyncResponse{
		Enabled: r.Enabled, State: r.State, Detail: r.Detail, Since: r.Since, LastSyncedAt: r.LastSyncedAt,
		RetryOffered: r.RetryOffered, Vault: r.Vault, Duplicate: r.Duplicate, NeedsConfirmation: r.NeedsConfirmation,
		Known: known,
	}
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
			Sync: knowledgeSyncResponseOf(h.Sync),
		})
	}
}

// knowledgeSyncRetryHandler serves POST /api/knowledge/sync/retry: Try
// again. Any server records the request; the process that runs ob acts on
// it at its next tick.
func (s *Server) knowledgeSyncRetryHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.knowledge == nil {
			s.writeError(w, http.StatusServiceUnavailable, "this server has no knowledge service")
			return
		}
		if err := s.knowledge.RetrySync(r.Context()); err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.writeJSON(w, http.StatusAccepted, map[string]string{"status": "requested"})
	}
}
