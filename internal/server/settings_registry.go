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

// SettingsRegistry is the settings of the registry with their values and
// sources (service.SettingsService).
type SettingsRegistry interface {
	List(ctx context.Context) ([]service.SettingValue, error)
	Get(ctx context.Context, key string) (service.SettingValue, error)
	Set(ctx context.Context, key string, raw json.RawMessage, by string) error
	Reset(ctx context.Context, key string) error
	Lists(ctx context.Context) ([]service.SettingList, error)
	SetEntry(ctx context.Context, list, name string, raw json.RawMessage, by string) error
	DeleteEntry(ctx context.Context, list, name string) error
	// SaveEntry and RemoveEntry are SetEntry and DeleteEntry, saying what
	// each change did: applied now, for new sessions, or at a restart.
	SaveEntry(ctx context.Context, list, name string, raw json.RawMessage, by string) ([]service.SettingEffect, error)
	RemoveEntry(ctx context.Context, list, name, by string) ([]service.SettingEffect, error)
	Export(ctx context.Context, pinned bool) ([]byte, error)
	FileOnlyValues(ctx context.Context) (map[string]string, error)
}

// SetSettingsService serves the settings kept in the database.
func (s *Server) SetSettingsService(settings SettingsRegistry) { s.settingsRegistry = settings }

// configSettingsHandler serves GET /api/config/settings: every registered
// setting, with its value, its source and whether it waits for a restart,
// and the file-only settings with their values (file_only_values).
func (s *Server) configSettingsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.settingsRegistry == nil {
			s.writeError(w, http.StatusServiceUnavailable, "settings are not available")
			return
		}
		list, err := s.settingsRegistry.List(r.Context())
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		fileValues, err := s.settingsRegistry.FileOnlyValues(r.Context())
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"settings": list, "file_only": config.FileOnlySettings(), "file_only_values": fileValues})
	}
}

// configSettingHandler serves PUT /api/config/settings/{key} {value} and
// DELETE (reset to the default). It answers the setting with effects: what
// the change did, as a list save answers.
func (s *Server) configSettingHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.settingsRegistry == nil {
			s.writeError(w, http.StatusServiceUnavailable, "settings are not available")
			return
		}
		key := r.PathValue("key")
		var err error
		switch r.Method {
		case http.MethodPut:
			var req struct {
				Value json.RawMessage `json:"value"`
			}
			if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Value) == 0 {
				s.writeError(w, http.StatusBadRequest, "want {\"value\": …}")
				return
			}
			err = s.settingsRegistry.Set(r.Context(), key, req.Value, "web")
			if errors.Is(err, service.ErrOwnRule) {
				s.proposeOwnRule(w, r, service.RuleChange{Key: key, Value: req.Value})
				return
			}
		case http.MethodDelete:
			err = s.settingsRegistry.Reset(r.Context(), key)
			if errors.Is(err, service.ErrOwnRule) {
				s.proposeOwnRule(w, r, service.RuleChange{Key: key, Delete: true})
				return
			}
		default:
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		switch {
		case errors.Is(err, config.ErrUnknownSetting):
			s.writeError(w, http.StatusNotFound, err.Error())
			return
		case errors.Is(err, service.ErrSettingPinned):
			s.writeError(w, http.StatusConflict, err.Error())
			return
		case err != nil:
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.broadcastSettingsChanged()
		value, err := s.settingsRegistry.Get(r.Context(), key)
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		// The setting, and what the change did (LEG-1106).
		s.writeJSON(w, http.StatusOK, struct {
			service.SettingValue
			Effects []service.SettingEffect `json:"effects"`
		}{value, []service.SettingEffect{s.settingEffect(r.Context(), value, r.Method == http.MethodDelete)}})
	}
}

// settingEffect is what a saved setting does, as the settings service
// says (keeping its audit row), else by its mode.
func (s *Server) settingEffect(ctx context.Context, v service.SettingValue, reset bool) service.SettingEffect {
	change := service.ChangeChanged
	if reset {
		change = service.ChangeRemoved
	}
	if e, ok := s.settingsRegistry.(interface {
		AppliedSetting(context.Context, service.SettingValue, string, string) service.SettingEffect
	}); ok {
		return e.AppliedSetting(ctx, v, change, "web")
	}
	return service.ModeEffect(v.Key, "", change, v.Mode)
}

// broadcastSettingsChanged tells every web UI that settings changed.
func (s *Server) broadcastSettingsChanged() {
	s.hub.Broadcast(WSMessage{Type: MsgSettingsChanged})
}

// configListsHandler serves GET /api/config/lists: every list of named
// entries, the file's (pinned) and the database's.
func (s *Server) configListsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.settingsRegistry == nil {
			s.writeError(w, http.StatusServiceUnavailable, "settings are not available")
			return
		}
		lists, err := s.settingsRegistry.Lists(r.Context())
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"lists": lists})
	}
}

// configListEntryHandler serves PUT /api/config/lists/{list}/{name}
// {value} and DELETE. It answers {status: "ok", effects}: for each change,
// whether it applied now, applies to new sessions, or needs a restart.
func (s *Server) configListEntryHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.settingsRegistry == nil {
			s.writeError(w, http.StatusServiceUnavailable, "settings are not available")
			return
		}
		list, name := r.PathValue("list"), r.PathValue("name")
		var err error
		var effects []service.SettingEffect
		switch r.Method {
		case http.MethodPut:
			var req struct {
				Value json.RawMessage `json:"value"`
			}
			if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Value) == 0 {
				s.writeError(w, http.StatusBadRequest, "want {\"value\": {…}}")
				return
			}
			effects, err = s.settingsRegistry.SaveEntry(r.Context(), list, name, req.Value, "web")
			if errors.Is(err, service.ErrOwnRule) {
				s.proposeOwnRule(w, r, service.RuleChange{Key: list, Name: name, Value: req.Value})
				return
			}
		case http.MethodDelete:
			effects, err = s.settingsRegistry.RemoveEntry(r.Context(), list, name, "web")
			if errors.Is(err, service.ErrOwnRule) {
				s.proposeOwnRule(w, r, service.RuleChange{Key: list, Name: name, Delete: true})
				return
			}
		default:
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		switch {
		case errors.Is(err, config.ErrUnknownSetting), errors.Is(err, store.ErrNotFound):
			s.writeError(w, http.StatusNotFound, err.Error())
		case errors.Is(err, config.ErrEntryPinned):
			s.writeError(w, http.StatusConflict, err.Error())
		case err != nil:
			s.writeError(w, http.StatusBadRequest, err.Error())
		default:
			s.broadcastSettingsChanged()
			if effects == nil {
				effects = []service.SettingEffect{}
			}
			s.writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "effects": effects})
		}
	}
}

// configExportHandler serves GET /api/config/export[?pinned=1]: the
// settings set here as YAML shaped like config.yaml, to download.
func (s *Server) configExportHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.settingsRegistry == nil {
			s.writeError(w, http.StatusServiceUnavailable, "settings are not available")
			return
		}
		out, err := s.settingsRegistry.Export(r.Context(), r.URL.Query().Get("pinned") == "1")
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="legato-settings.yaml"`)
		_, _ = w.Write(out)
	}
}

// ReeveRuleProposer puts a change to one of the Reeve's own rules to the
// person as a signed approval (service.ReeveRules).
type ReeveRuleProposer interface {
	Propose(ctx context.Context, change service.RuleChange, by string) (*service.Approval, error)
}

// SetReeveRules lets the settings routes put changes to the Reeve's own
// rules to a signed approval.
func (s *Server) SetReeveRules(rules ReeveRuleProposer) { s.reeveRules = rules }

// proposeOwnRule answers a change to one of the Reeve's own rules: 202 with
// the approval that will make it once signed, or 409 with no device to sign.
func (s *Server) proposeOwnRule(w http.ResponseWriter, r *http.Request, change service.RuleChange) {
	if s.reeveRules == nil {
		s.writeError(w, http.StatusConflict, service.ErrOwnRule.Error())
		return
	}
	approval, err := s.reeveRules.Propose(r.Context(), change, "web")
	switch {
	case errors.Is(err, service.ErrNoDeviceEnrolled):
		s.writeError(w, http.StatusConflict, err.Error())
	case err != nil:
		s.writeError(w, http.StatusBadRequest, err.Error())
	default:
		s.writeJSON(w, http.StatusAccepted, map[string]any{"status": "needs_signature", "approval_id": approval.ID})
	}
}
