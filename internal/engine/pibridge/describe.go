package pibridge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/leaf/jsonreply"
)

func (b *Bridge) registerDescriptionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/instance", func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		cwd := b.session.cwd
		b.mu.Unlock()
		jsonreply.Write(w, http.StatusOK, map[string]any{
			"pid":         os.Getpid(),
			"cwd":         cwd,
			"version":     ProtocolVersion,
			"sandboxMode": "",
		})
	})
	mux.HandleFunc("GET /v1/sessions/{id}/context", func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		usage := b.session.context
		b.mu.Unlock()
		jsonreply.Write(w, http.StatusOK, map[string]any{
			"contextWindow":    usage.window,
			"lastPromptTokens": usage.tokens,
		})
	})
	mux.HandleFunc("GET /v1/sessions/{id}/models", b.handleModels)
	mux.HandleFunc("GET /v1/sessions/{id}/model", func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		state := b.session.settingsState()
		b.mu.Unlock()
		jsonreply.Write(w, http.StatusOK, state)
	})
	mux.HandleFunc("POST /v1/sessions/{id}/model", b.handleModelChange)
	mux.HandleFunc("GET /v1/sessions/{id}/modes", func(w http.ResponseWriter, r *http.Request) {
		jsonreply.Write(w, http.StatusOK, []any{})
	})
	mux.HandleFunc("POST /v1/sessions/{id}/mode", func(w http.ResponseWriter, r *http.Request) {
		jsonreply.Write(w, http.StatusConflict, map[string]any{"error": "Pi sessions have no modes"})
	})
	mux.HandleFunc("GET /v1/sessions/{id}/commands", func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		cmds := append([]commandInfo{}, b.session.commands...)
		b.mu.Unlock()
		jsonreply.Write(w, http.StatusOK, cmds)
	})
	mux.HandleFunc("GET /v1/sessions/{id}/skills", func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		skills := append([]skillInfo{}, b.session.skills...)
		b.mu.Unlock()
		jsonreply.Write(w, http.StatusOK, skills)
	})
	mux.HandleFunc("GET /v1/sessions/{id}/subagents", func(w http.ResponseWriter, r *http.Request) {
		jsonreply.Write(w, http.StatusOK, []any{})
	})
	mux.HandleFunc("POST /v1/sessions/{id}/paths", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
}

func (b *Bridge) handleModels(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	entries := []modelListEntry{}
	seen := map[string]bool{}
	add := func(m piModel, isDefault bool) {
		ref := m.ref()
		if ref == "" || seen[ref] {
			return
		}
		seen[ref] = true
		entries = append(entries, modelListEntry{
			Ref:             ref,
			IsDefault:       isDefault,
			ContextWindow:   m.ContextWindow,
			InputModalities: m.Input,
		})
	}
	if b.session.model.ID != "" {
		add(b.session.model, true)
	}
	for _, m := range b.session.models {
		add(m, false)
	}
	jsonreply.Write(w, http.StatusOK, entries)
}

func (b *Bridge) handleModelChange(w http.ResponseWriter, r *http.Request) {
	var body map[string]json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil || body == nil {
		jsonreply.Write(w, http.StatusBadRequest, map[string]any{"error": "invalid model settings JSON"})
		return
	}
	var expected string
	_ = json.Unmarshal(body["expectedModel"], &expected)
	b.mu.Lock()
	current := b.session.model.ref()
	b.mu.Unlock()
	if expected != "" && expected != current {
		jsonreply.Write(w, http.StatusConflict, map[string]any{"error": "The model changed. Reopen its settings."})
		return
	}
	ctx, stop := context.WithTimeout(r.Context(), 15*time.Second)
	defer stop()

	if status, err := b.applyModelChange(ctx, body); err != nil {
		jsonreply.Write(w, status, map[string]any{"error": err.Error()})
		return
	}
	if status, err := b.applyThinkingChange(ctx, body); err != nil {
		jsonreply.Write(w, status, map[string]any{"error": err.Error()})
		return
	}

	b.mu.Lock()
	state := b.session.settingsState()
	to := b.session.model.ref()
	b.mu.Unlock()
	jsonreply.Write(w, http.StatusOK, map[string]any{"to": to, "settingsState": state})
}

func (b *Bridge) applyModelChange(ctx context.Context, body map[string]json.RawMessage) (int, error) {
	raw, chosen := body["model"]
	if !chosen || string(raw) == "null" {
		return 0, nil
	}
	var ref string
	if err := json.Unmarshal(raw, &ref); err != nil {
		return http.StatusBadRequest, errors.New("model must be a string or null")
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return 0, nil
	}
	b.mu.Lock()
	fallbackProvider := b.session.model.Provider
	b.mu.Unlock()
	provider, modelID := splitModelRef(ref, fallbackProvider)
	if provider == "" || modelID == "" {
		return http.StatusBadRequest, errors.New("model must name provider/model")
	}
	var switched piModel
	if err := b.conn.call(ctx, "set_model", map[string]any{"provider": provider, "modelId": modelID}, &switched); err != nil {
		var rpcErr *RPCError
		if errors.As(err, &rpcErr) {
			return http.StatusBadRequest, rpcErr
		}
		return http.StatusBadGateway, err
	}
	var levelsResp struct {
		Levels []string `json:"levels"`
	}
	_ = b.conn.call(ctx, "get_available_thinking_levels", nil, &levelsResp)
	var stateResp struct {
		ThinkingLevel string `json:"thinkingLevel"`
	}
	_ = b.conn.call(ctx, "get_state", nil, &stateResp)

	b.mu.Lock()
	b.session.model = switched
	if switched.ContextWindow > 0 {
		b.session.context.window = switched.ContextWindow
	}
	if len(levelsResp.Levels) > 0 {
		b.session.thinkingLevels = levelsResp.Levels
	}
	if stateResp.ThinkingLevel != "" {
		b.session.thinkingLevel = stateResp.ThinkingLevel
	}
	st := b.session.settingsState()
	b.publish([]nativeEvent{
		{"type": "model_changed", "to": switched.ref(), "settingsState": st},
		{"type": "model_settings_changed", "model": switched.ref(), "settingsState": st},
	})
	b.mu.Unlock()
	return 0, nil
}

func (b *Bridge) applyThinkingChange(ctx context.Context, body map[string]json.RawMessage) (int, error) {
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
			return http.StatusBadRequest, errors.New("reasoningEffort must be a string or null")
		}
		if err := b.conn.call(ctx, "set_thinking_level", map[string]any{"level": level}, nil); err != nil {
			var rpcErr *RPCError
			if errors.As(err, &rpcErr) {
				return http.StatusBadRequest, rpcErr
			}
			return http.StatusBadGateway, err
		}
		b.mu.Lock()
		b.session.thinkingLevel = level
		st := b.session.settingsState()
		b.publish([]nativeEvent{{"type": "model_settings_changed", "model": b.session.model.ref(), "settingsState": st}})
		b.mu.Unlock()
	}
	return 0, nil
}
