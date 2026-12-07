package acpbridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/leaf/jsonreply"
)

// commandInfo is a slash command the agent offers, in the shape the native
// panel lists Chimera's.
type commandInfo struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Body        string `json:"body"`
	Path        string `json:"path"`
	Source      string `json:"source"`
}

// modeListEntry is one mode in the shape the panel lists Chimera's.
type modeListEntry struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Cycle       bool   `json:"cycle"`
}

type modelListEntry struct {
	Ref           string `json:"ref"`
	IsDefault     bool   `json:"isDefault"`
	ContextWindow int    `json:"contextWindow,omitempty"`
}

var errNoOption = errors.New("the agent offers no such setting")

// registerDescriptionRoutes serves the parts of the native protocol the panel
// asks for beside the snapshot. What ACP has no counterpart for (skills,
// subagents) answers an empty list, so the panel hides the control.
func (b *Bridge) registerDescriptionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/instance", func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		cwd := b.session.cwd
		b.mu.Unlock()
		jsonreply.Write(w, http.StatusOK, map[string]any{"pid": os.Getpid(), "cwd": cwd, "version": ProtocolVersion, "sandboxMode": ""})
	})
	mux.HandleFunc("GET /v1/sessions/{id}/context", func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		usage := b.session.context
		b.mu.Unlock()
		jsonreply.Write(w, http.StatusOK, map[string]any{"contextWindow": usage.window, "lastPromptTokens": usage.tokens})
	})
	mux.HandleFunc("GET /v1/sessions/{id}/models", b.handleModels)
	mux.HandleFunc("GET /v1/sessions/{id}/model", func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		state := b.session.settingsState(b.profile.ModelProvider)
		b.mu.Unlock()
		jsonreply.Write(w, http.StatusOK, state)
	})
	mux.HandleFunc("POST /v1/sessions/{id}/model", b.handleModelChange)
	mux.HandleFunc("GET /v1/sessions/{id}/modes", func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		modes := make([]modeListEntry, 0, len(b.session.modes.available))
		for _, mode := range b.session.modes.available {
			modes = append(modes, modeListEntry{Name: mode.ID, Description: firstNonEmpty(mode.Description, mode.Name)})
		}
		b.mu.Unlock()
		jsonreply.Write(w, http.StatusOK, modes)
	})
	mux.HandleFunc("POST /v1/sessions/{id}/mode", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Mode string `json:"mode"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil || body.Mode == "" {
			jsonreply.Write(w, http.StatusBadRequest, map[string]any{"error": "mode required"})
			return
		}
		ctx, stop := context.WithTimeout(r.Context(), 10*time.Second)
		defer stop()
		if err := b.setMode(ctx, body.Mode); err != nil {
			status := http.StatusBadGateway
			if errors.Is(err, errNoOption) {
				status = http.StatusConflict
			}
			jsonreply.Write(w, status, map[string]any{"error": err.Error()})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /v1/sessions/{id}/commands", func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		commands := append([]commandInfo{}, b.commands...)
		b.mu.Unlock()
		jsonreply.Write(w, http.StatusOK, commands)
	})
	for _, list := range []string{"skills", "subagents"} {
		mux.HandleFunc("GET /v1/sessions/{id}/"+list, func(w http.ResponseWriter, r *http.Request) {
			jsonreply.Write(w, http.StatusOK, []any{})
		})
	}
	// Chimera grants sandbox access per attached path. An ACP agent decides
	// file access itself, inside Legato's sandbox: nothing to grant.
	mux.HandleFunc("POST /v1/sessions/{id}/paths", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
}

// handleModels lists the models the agent offers, the one in use first.
func (b *Bridge) handleModels(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entries := []modelListEntry{}
	model, ok := b.session.option(categoryModel)
	if !ok {
		jsonreply.Write(w, http.StatusOK, entries)
		return
	}
	provider := b.profile.ModelProvider
	listed := map[string]bool{}
	add := func(value string, isDefault bool) {
		if value == "" || listed[value] {
			return
		}
		listed[value] = true
		entry := modelListEntry{Ref: provider + "/" + value, IsDefault: isDefault}
		if value == model.CurrentValue {
			entry.ContextWindow = b.session.context.window
		}
		entries = append(entries, entry)
	}
	add(model.CurrentValue, true)
	for _, choice := range model.Choices {
		add(choice.Value, false)
	}
	jsonreply.Write(w, http.StatusOK, entries)
}

// handleModelChange sets a model, or how hard it thinks, through the agent's
// config options. The agent applies the change at once.
func (b *Bridge) handleModelChange(w http.ResponseWriter, r *http.Request) {
	var body map[string]json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil || body == nil {
		jsonreply.Write(w, http.StatusBadRequest, map[string]any{"error": "invalid model settings JSON"})
		return
	}
	provider := b.profile.ModelProvider
	var expected string
	_ = json.Unmarshal(body["expectedModel"], &expected)
	b.mu.Lock()
	current := b.session.modelRef(provider)
	b.mu.Unlock()
	if expected != "" && expected != current {
		jsonreply.Write(w, http.StatusConflict, map[string]any{"error": "The model changed. Reopen its settings."})
		return
	}
	ctx, stop := context.WithTimeout(r.Context(), 10*time.Second)
	defer stop()
	for _, apply := range []func(context.Context, map[string]json.RawMessage) (int, error){b.chooseModel, b.chooseEffort} {
		if status, err := apply(ctx, body); err != nil {
			jsonreply.Write(w, status, map[string]any{"error": err.Error()})
			return
		}
	}
	b.mu.Lock()
	state := b.session.settingsState(provider)
	to := b.session.modelRef(provider)
	b.mu.Unlock()
	jsonreply.Write(w, http.StatusOK, map[string]any{"to": to, "settingsState": state})
}

// chooseModel sets the model a change names, if it names one.
func (b *Bridge) chooseModel(ctx context.Context, body map[string]json.RawMessage) (int, error) {
	raw, chosen := body["model"]
	if !chosen || string(raw) == "null" {
		return 0, nil
	}
	var ref string
	if err := json.Unmarshal(raw, &ref); err != nil {
		return http.StatusBadRequest, errors.New("model must be a string or null")
	}
	model := strings.TrimPrefix(strings.TrimSpace(ref), b.profile.ModelProvider+"/")
	if model == "" {
		return 0, nil
	}
	if err := b.setModel(ctx, model); err != nil {
		return optionStatus(err), err
	}
	return 0, nil
}

// chooseEffort sets how hard the model thinks, if the change says.
func (b *Bridge) chooseEffort(ctx context.Context, body map[string]json.RawMessage) (int, error) {
	raw, present := body["settings"]
	if !present {
		return 0, nil
	}
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(raw, &settings); err != nil {
		return http.StatusBadRequest, errors.New("settings must be an object")
	}
	for name, value := range settings {
		if name != effortSetting {
			return http.StatusBadRequest, errors.New(name + " cannot be adjusted for this session")
		}
		if string(value) == "null" {
			continue
		}
		var level string
		if err := json.Unmarshal(value, &level); err != nil || level == "" {
			return http.StatusBadRequest, errors.New("effort must be a string or null")
		}
		if err := b.setOption(ctx, categoryThought, level); err != nil {
			return optionStatus(err), err
		}
	}
	return 0, nil
}

func optionStatus(err error) int {
	if errors.Is(err, errNoOption) {
		return http.StatusBadRequest
	}
	return http.StatusBadGateway
}

func (b *Bridge) setModel(ctx context.Context, model string) error {
	return b.setOption(ctx, categoryModel, model)
}

// setOption sets the agent's config option of a category to value.
func (b *Bridge) setOption(ctx context.Context, category, value string) error {
	b.mu.Lock()
	id := b.session.id
	option, ok := b.session.option(category)
	b.mu.Unlock()
	if !ok {
		return fmt.Errorf("%w: %s", errNoOption, category)
	}
	if !option.offers(value) {
		return fmt.Errorf("%w: %s is not one of %s", errNoOption, value, strings.Join(option.values(), ", "))
	}
	if option.CurrentValue == value {
		return nil
	}
	var answered struct {
		ConfigOptions []configOption `json:"configOptions"`
	}
	params := map[string]any{"sessionId": id, "configId": option.ID, "value": value}
	if err := b.conn.call(ctx, "session/set_config_option", params, &answered); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	options := answered.ConfigOptions
	if options == nil {
		// An agent that answers without the list has taken the value.
		options = append([]configOption{}, b.session.options...)
		for index := range options {
			if options[index].ID == option.ID {
				options[index].CurrentValue = value
			}
		}
	}
	b.publish(b.applyOptions(options))
	return nil
}

// setMode switches the session's mode (session/set_mode).
func (b *Bridge) setMode(ctx context.Context, mode string) error {
	b.mu.Lock()
	id, modes := b.session.id, b.session.modes
	b.mu.Unlock()
	known := false
	var names []string
	for _, available := range modes.available {
		names = append(names, available.ID)
		known = known || available.ID == mode
	}
	if !known {
		if len(names) == 0 {
			return fmt.Errorf("%w: this session has no modes", errNoOption)
		}
		return fmt.Errorf("%w: %s is not one of %s", errNoOption, mode, strings.Join(names, ", "))
	}
	if modes.current == mode {
		return nil
	}
	if err := b.conn.call(ctx, "session/set_mode", map[string]any{"sessionId": id, "modeId": mode}, nil); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.session.modes.current != mode {
		b.session.modes.current = mode
		b.publish([]nativeEvent{{"type": "mode_changed", "mode": mode}})
	}
	return nil
}
