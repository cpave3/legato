package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

func (s *Server) SetAttentionService(attention *service.AttentionService) {
	s.attention = attention
}

func (s *Server) requireAttentionService(w http.ResponseWriter) bool {
	if s.attention != nil {
		return true
	}
	s.writeError(w, http.StatusServiceUnavailable, "attention service not available")
	return false
}

func (s *Server) attentionHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if !s.requireAttentionService(w) {
			return
		}
		filter := service.AttentionFilter{
			Producer: r.URL.Query().Get("producer"),
			Category: r.URL.Query().Get("category"),
			Urgency:  r.URL.Query().Get("urgency"),
			TaskID:   r.URL.Query().Get("task_id"),
		}
		items, err := s.attention.List(r.Context(), filter)
		if err != nil {
			s.writeAttentionError(w, err)
			return
		}
		// The needs-you rail's view: what needs the operator and alerts, of
		// the groups its settings switch on, and how many groups and FYI
		// items it leaves out, for its footer.
		if r.URL.Query().Get("view") == "rail" {
			rail := s.railConfig(r.Context())
			hidden := []string{}
			for _, group := range config.RailGroups {
				if !rail.Shows(group) {
					hidden = append(hidden, group)
				}
			}
			fyi := 0
			for _, item := range items {
				if item.Tier == service.AttentionTierFYI {
					fyi++
				}
			}
			items, err = s.railView(r.Context(), items, rail)
			if err != nil {
				s.writeAttentionError(w, err)
				return
			}
			s.writeJSON(w, http.StatusOK, struct {
				Items       []service.AttentionItem `json:"items"`
				Total       int                     `json:"total"`
				Hidden      int                     `json:"hidden_groups"`
				HiddenNames []string                `json:"hidden_names"`
				// Attention's items the rail leaves to the Attention page.
				FYI int `json:"fyi"`
				// How long the phone's sheet stays closed once closed.
				Snooze int `json:"snooze_seconds"`
			}{Items: items, Total: len(items), Hidden: len(hidden), FYI: fyi, HiddenNames: hidden, Snooze: int(rail.SnoozeDuration().Seconds())})
			return
		}
		s.writeJSON(w, http.StatusOK, struct {
			Items []service.AttentionItem `json:"items"`
			Total int                     `json:"total"`
		}{Items: items, Total: len(items)})
	}
}

func (s *Server) attentionActionHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if !s.requireAttentionService(w) {
			return
		}
		var request service.AttentionActionRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			s.writeError(w, http.StatusBadRequest, "invalid action request")
			return
		}
		request.ActionID = r.PathValue("action_id")
		if err := s.attention.Execute(r.Context(), r.PathValue("id"), request); err != nil {
			s.writeAttentionError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) attentionDismissHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if !s.requireAttentionService(w) {
			return
		}
		// The revision the caller saw, under the name an action's body has
		// or the one the list gives it.
		var request struct {
			ExpectedRevision string `json:"expected_revision"`
			SourceRevision   string `json:"source_revision"`
		}
		err := json.NewDecoder(r.Body).Decode(&request)
		revision := request.ExpectedRevision
		if revision == "" {
			revision = request.SourceRevision
		}
		if err != nil || revision == "" {
			s.writeError(w, http.StatusBadRequest, `dismiss needs the revision you saw: {"expected_revision": "<the item's source_revision from GET /api/attention>"}`)
			return
		}
		if err := s.attention.Dismiss(r.Context(), r.PathValue("id"), revision); err != nil {
			s.writeAttentionError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) writeAttentionError(w http.ResponseWriter, err error) {
	// What the action would start is going already: say where, so the
	// web UI opens it instead.
	var elsewhere *service.AttentionElsewhereError
	if errors.As(err, &elsewhere) {
		s.writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error(), "href": elsewhere.Href})
		return
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.writeError(w, http.StatusNotFound, "attention item not found")
	case errors.Is(err, service.ErrAttentionConflict):
		s.writeError(w, http.StatusConflict, err.Error())
	default:
		s.writeError(w, http.StatusBadRequest, err.Error())
	}
}

// effectiveSettings is the part of the settings service that gives the
// effective configuration, read on each use.
type effectiveSettings interface {
	Effective(ctx context.Context) (*config.Config, error)
}

// railConfig is the needs-you rail's switches as they stand now; their
// defaults without a settings service.
func (s *Server) railConfig(ctx context.Context) config.RailConfig {
	if settings, ok := s.settingsRegistry.(effectiveSettings); ok {
		if cfg, err := settings.Effective(ctx); err == nil && cfg != nil {
			return cfg.Web.Rail
		}
	}
	return config.RailConfig{}
}

// railCount is how many items the needs-you rail shows.
func (s *Server) railCount(ctx context.Context) (int, error) {
	if s.attention == nil {
		return 0, nil
	}
	items, err := s.attention.List(ctx, service.AttentionFilter{})
	if err != nil {
		return 0, err
	}
	items, err = s.railView(ctx, items, s.railConfig(ctx))
	return len(items), err
}

// railView is the rail's items: by its settings, and one item for one wait
// (service.RailAsks).
func (s *Server) railView(ctx context.Context, items []service.AttentionItem, rail config.RailConfig) ([]service.AttentionItem, error) {
	asks, err := s.attention.RailAsks(ctx)
	if err != nil {
		return nil, err
	}
	return service.RailView(items, rail, asks), nil
}
