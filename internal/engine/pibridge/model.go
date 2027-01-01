package pibridge

import "strings"

const effortSetting = "reasoningEffort"

// piModel mirrors Pi's Model object from get_state / get_available_models.
type piModel struct {
	LegatoCapacity int      `json:"legatoCapacity,omitempty"`
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Provider       string   `json:"provider"`
	Input          []string `json:"input"`
	Reasoning      bool     `json:"reasoning"`
	ContextWindow  int      `json:"contextWindow"`
	MaxTokens      int      `json:"maxTokens"`
}

func (m piModel) ref() string {
	if m.Provider == "" {
		return m.ID
	}
	if m.ID == "" {
		return ""
	}
	return m.Provider + "/" + m.ID
}

// splitModelRef splits "provider/modelId" into (provider, modelId). Model IDs
// may contain spaces, parentheses, colons, or slashes after the first slash.
func splitModelRef(ref, fallbackProvider string) (provider, modelID string) {
	ref = strings.TrimSpace(ref)
	if p, id, ok := strings.Cut(ref, "/"); ok && p != "" && id != "" {
		return p, id
	}
	return fallbackProvider, ref
}

type modelListEntry struct {
	Ref             string   `json:"ref"`
	IsDefault       bool     `json:"isDefault"`
	ContextWindow   int      `json:"contextWindow,omitempty"`
	InputModalities []string `json:"inputModalities,omitempty"`
}

type modelState struct {
	Model        string            `json:"model"`
	Overrides    map[string]any    `json:"overrides"`
	Defaults     map[string]any    `json:"defaults"`
	Effective    map[string]any    `json:"effective"`
	Capabilities modelCapabilities `json:"capabilities"`
}

type modelCapabilities struct {
	SchemaVersion int                          `json:"schemaVersion"`
	ModelID       string                       `json:"modelId"`
	Profile       string                       `json:"profile"`
	Source        string                       `json:"source"`
	Fingerprint   string                       `json:"fingerprint"`
	Settings      map[string]settingCapability `json:"settings"`
}

type settingCapability struct {
	Status  string   `json:"status"`
	Type    string   `json:"type"`
	Values  []string `json:"values,omitempty"`
	Default any      `json:"default,omitempty"`
}

func (s *session) settingsState() modelState {
	ref := s.model.ref()
	state := modelState{
		Model:     ref,
		Overrides: map[string]any{},
		Defaults:  map[string]any{},
		Effective: map[string]any{},
		Capabilities: modelCapabilities{
			SchemaVersion: 1,
			ModelID:       s.model.ID,
			Profile:       s.model.Provider,
			Source:        ProtocolVersion,
			Fingerprint:   ref,
			Settings:      map[string]settingCapability{},
		},
	}
	if len(s.thinkingLevels) > 0 {
		levels := append([]string(nil), s.thinkingLevels...)
		state.Capabilities.Settings[effortSetting] = settingCapability{
			Status:  "supported",
			Type:    "enum",
			Values:  levels,
			Default: s.thinkingLevel,
		}
		if s.thinkingLevel != "" {
			state.Defaults[effortSetting] = s.thinkingLevel
			state.Effective[effortSetting] = s.thinkingLevel
		}
	}
	return state
}
