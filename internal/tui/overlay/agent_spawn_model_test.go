package overlay

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func testSpawnModelCaps() map[string]SpawnModelCapabilities {
	return map[string]SpawnModelCapabilities{
		"chimera": {
			SupportsSelection:   true,
			SupportsEnumeration: true,
			AllowsCustom:        true,
			ProviderQualified:   true,
			DefaultModel:        "default/fast",
			Models: []SpawnModelOption{
				{ID: "default/fast", Label: "Fast", IsDefault: true},
				{ID: "local/My Model With Spaces", Label: "Local Spaced"},
			},
		},
		"claude-code": {
			SupportsSelection:   true,
			SupportsEnumeration: false,
			AllowsCustom:        true,
			Models:              nil,
			Note:                "Enter a model ID or alias.",
		},
		"antigravity": {
			SupportsSelection:   true,
			SupportsEnumeration: true,
			AllowsCustom:        false,
			Models: []SpawnModelOption{
				{ID: "gemini-4-neon-high", Label: "Gemini Neon (High)"},
			},
		},
		"shell": {
			SupportsSelection: false,
			Note:              "Shell sessions do not use a model.",
		},
	}
}

func TestAgentSpawnModelSelectionAndAgentSwitchClearsStaleModel(t *testing.T) {
	t.Parallel()
	m := NewAgentSpawn([]string{"antigravity", "chimera", "claude-code"}, "chimera", "/tmp", "T-1", "Fix").
		WithModels(testSpawnModelCaps())

	// Task-bound starts on agent (index 0 = default -> chimera).
	// Tab moves to model, right twice selects "local/My Model With Spaces".
	m, _ = spawnKey(t, m, keyTab, keyRight, keyRight)
	if got := m.selectedModel(); got != "local/My Model With Spaces" {
		t.Fatalf("selectedModel = %q, want local/My Model With Spaces", got)
	}

	// Submitting while Agent is Default pins AgentKind to defaultAdapter ("chimera").
	_, msg := spawnKey(t, m, keyEnter)
	submit, ok := msg.(AgentSpawnSubmitMsg)
	if !ok {
		t.Fatalf("msg = %T, want AgentSpawnSubmitMsg", msg)
	}
	if submit.AgentKind != "chimera" || submit.Model != "local/My Model With Spaces" {
		t.Fatalf("submit = %+v, want chimera + local/My Model With Spaces", submit)
	}

	// Switching agent clears the stale Chimera model.
	m, _ = spawnKey(t, m, keyShiftTab, keyRight) // agent -> antigravity
	if got := m.selectedModel(); got != "" {
		t.Fatalf("stale model after agent switch = %q, want empty", got)
	}

	// Antigravity has AllowsCustom=false: cycling stops at the last enumerated model.
	m, _ = spawnKey(t, m, keyTab, keyRight, keyRight, keyRight)
	if got := m.selectedModel(); got != "gemini-4-neon-high" {
		t.Fatalf("antigravity model = %q, want gemini-4-neon-high", got)
	}

	// Switch to Claude Code (unenumerated, AllowsCustom=true) and type a custom model.
	m, _ = spawnKey(t, m, keyShiftTab, keyRight, keyRight) // chimera -> claude-code
	if got := m.selectedModel(); got != "" {
		t.Fatalf("stale model after switching to claude-code = %q", got)
	}
	m, _ = spawnKey(t, m, keyTab, runes("claude-opus-4-7"))
	if got := m.selectedModel(); got != "claude-opus-4-7" {
		t.Fatalf("typed claude model = %q, want claude-opus-4-7", got)
	}

	// Switch to Shell: clears model, skips model field on Tab, submits empty Model.
	m, _ = spawnKey(t, m, keyShiftTab, keyRight) // shell
	if got := m.selectedModel(); got != "" {
		t.Fatalf("shell model = %q, want empty", got)
	}
	if !strings.Contains(m.View(), "Shell sessions do not use a model.") {
		t.Fatalf("view missing shell model note:\n%s", m.View())
	}
	m, _ = spawnKey(t, m, keyTab)
	if m.focus == spawnFocusModel {
		t.Fatalf("Tab focused model on shell adapter")
	}
	_, msg = spawnKey(t, m, keyEnter)
	submit = msg.(AgentSpawnSubmitMsg)
	if submit.AgentKind != "shell" || submit.Model != "" {
		t.Fatalf("shell submit = %+v, want shell with empty model", submit)
	}
}

func TestAgentSpawnCustomModelInputSupportsSpaces(t *testing.T) {
	t.Parallel()
	m := NewAgentSpawn([]string{"chimera"}, "chimera", "/tmp", "T-1", "Fix").
		WithModels(testSpawnModelCaps())

	// Tab to model, right 3 times (0=default, 1=fast, 2=My Model With Spaces, 3=custom).
	m, _ = spawnKey(t, m, keyTab, keyRight, keyRight, keyRight,
		runes("local/My"), tea.KeyMsg{Type: tea.KeySpace}, runes("Model"))
	if got := m.selectedModel(); got != "local/My Model" {
		t.Fatalf("custom model = %q, want %q", got, "local/My Model")
	}
	_, msg := spawnKey(t, m, keyEnter)
	submit := msg.(AgentSpawnSubmitMsg)
	if submit.Model != "local/My Model" {
		t.Fatalf("submit.Model = %q, want %q", submit.Model, "local/My Model")
	}
}

func TestAgentSessionOverlayClearsModelOnResumeAndKeepsItOnNew(t *testing.T) {
	t.Parallel()
	base := AgentSpawnSubmitMsg{TaskID: "T-1", AgentKind: "chimera", Model: "local/My Model"}
	ov := NewAgentSession(base, "sess-1", "chimera")
	if !strings.Contains(ov.View(), "local/My Model") {
		t.Errorf("session overlay view should note chosen model for new session:\n%s", ov.View())
	}

	_, resumeCmd := ov.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
	resumeChoice := resumeCmd().(AgentSessionChoiceMsg)
	if !resumeChoice.Resume || resumeChoice.Spawn.Model != "" {
		t.Fatalf("resume choice = %+v, want Resume=true and empty Model", resumeChoice)
	}

	_, newCmd := ov.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("n")})
	newChoice := newCmd().(AgentSessionChoiceMsg)
	if newChoice.Resume || newChoice.Spawn.Model != "local/My Model" {
		t.Fatalf("new choice = %+v, want Resume=false and Model=local/My Model", newChoice)
	}
}
