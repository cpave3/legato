package hooks_test

import (
	"testing"

	"github.com/cpave3/legato/internal/engine/hooks"
)

// Codex and a legacy Chimera do not pass an MCP server's instructions to
// their model, so the knowledge guidance goes in their launch prompt; only
// a session that really has Legato's tools gets it (LEG-841).
func TestOnlyASessionWithLegatosToolsButNotItsInstructionsTakesKnowledgeInItsLaunchPrompt(t *testing.T) {
	codex := hooks.NewCodexAdapter("/usr/bin/legato")
	if codex.KnowledgeInLaunchPrompt() {
		t.Error("codex without MCP tools takes the knowledge guidance")
	}
	codex.SetMCPTools(true)
	if !codex.KnowledgeInLaunchPrompt() {
		t.Error("codex with MCP tools does not take the knowledge guidance")
	}

	legacy := func(probe bool) *hooks.ChimeraAdapter {
		a := hooks.NewChimeraAdapter("/usr/bin/legato")
		a.SetMCPTools(true, nil)
		a.SetMCPConfigProbe(func() bool { return probe })
		return a
	}
	if !legacy(true).KnowledgeInLaunchPrompt() {
		t.Error("legacy chimera with --mcp-config does not take the knowledge guidance")
	}
	if legacy(false).KnowledgeInLaunchPrompt() {
		t.Error("chimera that does not accept --mcp-config takes the knowledge guidance")
	}
	modded := legacy(true)
	modded.SetModDir("/var/lib/legato/chimera-mod")
	if modded.KnowledgeInLaunchPrompt() {
		t.Error("mod-enabled chimera, which reads the server's instructions, takes the knowledge guidance")
	}
	off := hooks.NewChimeraAdapter("/usr/bin/legato")
	off.SetMCPConfigProbe(func() bool { return true })
	if off.KnowledgeInLaunchPrompt() {
		t.Error("chimera with MCP tools off takes the knowledge guidance")
	}
	own := legacy(true)
	own.SetLaunchArgs([]string{"--mcp-config", "{}"})
	if own.KnowledgeInLaunchPrompt() {
		t.Error("chimera with the operator's own --mcp-config takes the knowledge guidance")
	}
}
