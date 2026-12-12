package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/service"
)

// SettingsLookup finds, reads and checks settings by name
// (service.SettingsService): what the Reeve's settings tool and legato
// config search|get|set read. A SettingsRegistry may implement it.
type SettingsLookup interface {
	Search(ctx context.Context, query string, limit int) ([]service.SettingHit, error)
	Describe(ctx context.Context, ref string) (service.SettingDetail, error)
	PlanChange(ctx context.Context, ref string, value json.RawMessage, action string) (service.SettingChange, error)
}

// SettingsExplainer says which value a combined setting takes
// (service.SettingsExplainer).
type SettingsExplainer interface {
	Explain(ctx context.Context, key, repo, loop string) (service.SettingExplanation, error)
}

// SetSettingsExplainer serves GET /api/config/explain.
func (s *Server) SetSettingsExplainer(e SettingsExplainer) { s.settingsExplainer = e }

func (s *Server) settingsLookup(w http.ResponseWriter) (SettingsLookup, bool) {
	lookup, ok := s.settingsRegistry.(SettingsLookup)
	if !ok {
		s.writeError(w, http.StatusServiceUnavailable, "settings are not available")
	}
	return lookup, ok
}

func (s *Server) writeLookupError(w http.ResponseWriter, err error) {
	if errors.Is(err, config.ErrUnknownSetting) {
		s.writeError(w, http.StatusNotFound, err.Error())
		return
	}
	s.writeError(w, http.StatusBadRequest, err.Error())
}

// configSearchHandler serves GET /api/config/search?q=…[&limit=N]: the
// settings, lists, entries and fields that match, best first.
func (s *Server) configSearchHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		lookup, ok := s.settingsLookup(w)
		if !ok {
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		hits, err := lookup.Search(r.Context(), r.URL.Query().Get("q"), limit)
		if err != nil {
			s.writeLookupError(w, err)
			return
		}
		if hits == nil {
			hits = []service.SettingHit{}
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"hits": hits})
	}
}

// configDescribeHandler serves GET /api/config/describe?ref=…: one setting,
// list, entry or field in full.
func (s *Server) configDescribeHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		lookup, ok := s.settingsLookup(w)
		if !ok {
			return
		}
		detail, err := lookup.Describe(r.Context(), r.URL.Query().Get("ref"))
		if err != nil {
			s.writeLookupError(w, err)
			return
		}
		s.writeJSON(w, http.StatusOK, detail)
	}
}

// configCheckHandler serves POST /api/config/check {ref, value, action}:
// the change checked and planned (its calls, class, before and after),
// writing nothing.
func (s *Server) configCheckHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		lookup, ok := s.settingsLookup(w)
		if !ok {
			return
		}
		var req struct {
			Ref    string          `json:"ref"`
			Value  json.RawMessage `json:"value"`
			Action string          `json:"action"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || req.Ref == "" {
			s.writeError(w, http.StatusBadRequest, "want {\"ref\": \"…\", \"value\": …, \"action\": \"set|reset|delete\"}")
			return
		}
		plan, err := lookup.PlanChange(r.Context(), req.Ref, req.Value, req.Action)
		if err != nil {
			s.writeLookupError(w, err)
			return
		}
		s.writeJSON(w, http.StatusOK, plan)
	}
}

// configExplainHandler serves GET /api/config/explain?key=…[&repo=…][&loop=…]:
// which value a combined setting takes, and the order its candidates are
// taken in.
func (s *Server) configExplainHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.settingsExplainer == nil {
			s.writeError(w, http.StatusServiceUnavailable, "explain is not available")
			return
		}
		q := r.URL.Query()
		out, err := s.settingsExplainer.Explain(r.Context(), q.Get("key"), q.Get("repo"), q.Get("loop"))
		if err != nil {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, out)
	}
}
