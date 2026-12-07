package acpbridge

import (
	"encoding/json"
)

// effortSetting is the name the native panel's model settings use for how
// hard the model thinks: an ACP config option of category thought_level.
const effortSetting = "reasoningEffort"

// The categories of ACP config options the panel has controls for.
const (
	categoryModel   = "model"
	categoryThought = "thought_level"
)

// configOption is one setting an ACP agent lets its client change
// (session/set_config_option). Only select options are read.
type configOption struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Category     string         `json:"category"`
	Type         string         `json:"type"`
	CurrentValue string         `json:"currentValue"`
	Choices      []configChoice `json:"-"`
}

type configChoice struct {
	Value string `json:"value"`
	Name  string `json:"name"`
}

// UnmarshalJSON reads an option's choices, which ACP sends flat or in
// groups, and its current value, which may be other than a string for an
// option the bridge does not use.
func (o *configOption) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID           string          `json:"id"`
		Name         string          `json:"name"`
		Category     string          `json:"category"`
		Type         string          `json:"type"`
		CurrentValue json.RawMessage `json:"currentValue"`
		Options      json.RawMessage `json:"options"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	o.ID, o.Name, o.Category, o.Type = raw.ID, raw.Name, raw.Category, raw.Type
	o.CurrentValue = ""
	_ = json.Unmarshal(raw.CurrentValue, &o.CurrentValue)
	o.Choices = nil
	var entries []struct {
		Value   *string        `json:"value"`
		Name    string         `json:"name"`
		Options []configChoice `json:"options"`
	}
	if json.Unmarshal(raw.Options, &entries) != nil {
		return nil
	}
	for _, entry := range entries {
		if entry.Value != nil {
			o.Choices = append(o.Choices, configChoice{Value: *entry.Value, Name: entry.Name})
			continue
		}
		o.Choices = append(o.Choices, entry.Options...)
	}
	return nil
}

func (o configOption) values() []string {
	values := make([]string, 0, len(o.Choices))
	for _, choice := range o.Choices {
		values = append(values, choice.Value)
	}
	return values
}

func (o configOption) offers(value string) bool {
	for _, choice := range o.Choices {
		if choice.Value == value {
			return true
		}
	}
	return false
}

// modeState is the agent's session modes (session/set_mode).
type modeState struct {
	current   string
	available []modeInfo
}

type modeInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// modeSet reads ACP's SessionModeState.
type modeSet struct {
	CurrentModeID  string     `json:"currentModeId"`
	AvailableModes []modeInfo `json:"availableModes"`
}

func (s *session) setModes(set *modeSet) {
	if set == nil {
		return
	}
	s.modes = modeState{current: set.CurrentModeID, available: set.AvailableModes}
}

// option is the first config option of a category, if the agent offers one.
func (s *session) option(category string) (configOption, bool) {
	for _, option := range s.options {
		if option.Category == category && option.Type == "select" {
			return option, true
		}
	}
	return configOption{}, false
}

// modelID is the model the session uses, "" when the agent does not say.
func (s *session) modelID() string {
	if model, ok := s.option(categoryModel); ok {
		return model.CurrentValue
	}
	return ""
}

// modelState is the model settings contract the native panel reads and
// writes: what is chosen, what the session would use on its own, the result
// of the two, and which settings can be adjusted at all. An ACP agent applies
// a change at once, so nothing is ever held as an override.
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

func (s *session) modelRef(provider string) string {
	return provider + "/" + s.modelID()
}

func (s *session) settingsState(provider string) modelState {
	state := modelState{
		Model:     s.modelRef(provider),
		Overrides: map[string]any{},
		Defaults:  map[string]any{},
		Effective: map[string]any{},
		Capabilities: modelCapabilities{
			SchemaVersion: 1, ModelID: s.modelID(), Profile: provider, Source: ProtocolVersion,
			Fingerprint: s.modelID(), Settings: map[string]settingCapability{},
		},
	}
	if thought, ok := s.option(categoryThought); ok && len(thought.Choices) > 0 {
		state.Capabilities.Settings[effortSetting] = settingCapability{
			Status: "supported", Type: "enum", Values: thought.values(), Default: thought.CurrentValue,
		}
		if thought.CurrentValue != "" {
			state.Defaults[effortSetting] = thought.CurrentValue
			state.Effective[effortSetting] = thought.CurrentValue
		}
	}
	return state
}
