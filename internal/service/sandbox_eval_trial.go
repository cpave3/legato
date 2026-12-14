package service

import (
	"encoding/json"
	"path/filepath"

	"github.com/cpave3/legato/internal/engine/sandbox"
)

// A trial's agent (an execution with an eval mark: a pure trial's or a
// shadow's) reaches no real outside system through its agent tool's own
// MCP servers. Legato's MCP server already offers it none of the operator's
// MCP connections (MCPSessionEval, MCPSessionShadow), but Claude Code and
// Codex load the operator's own servers from their settings in every
// project: Claude Code's ~/.claude.json (mcpServers, and each project's
// under projects, kept only as its trust) and Codex's config.toml (mcp_servers). A trial's reviewer
// once read the real Burnlite ticket a fixture's pull request named, so it
// knew more than the fixture told it. A trial's sandbox therefore mounts
// copies of those files without them, as a blind session's does
// (stripClaudeJSON, stripCodexConfig), and turns Claude Code's claude.ai
// connectors off (ENABLE_CLAUDEAI_MCP_SERVERS). Everything else of the
// tool's state is the trial's as for any agent. A blind session already
// gets its own copies; a trial that is blind too keeps those.
//
// Known gaps: Chimera's and Antigravity's own MCP configuration is not
// stripped (Legato does not know where they keep it), and a plugin the
// operator installed in Claude Code that brings an MCP server still loads.

// claudeAIMCPOff is Claude Code's variable that turns off the MCP servers
// of the operator's claude.ai connectors.
const claudeAIMCPOff = "ENABLE_CLAUDEAI_MCP_SERVERS"

// SandboxEvalTrial is what a trial's sandbox mounts in place of its tool's
// own MCP configuration.
type SandboxEvalTrial struct {
	// ClaudeJSONCopy is Claude Code's ~/.claude.json without its MCP
	// servers, each project kept only as its trust and the trial's working
	// folder trusted (trialClaudeJSON), mounted read-write at ClaudeJSONAt.
	ClaudeJSONCopy, ClaudeJSONAt string
	// CodexConfigCopy is Codex's config.toml without its MCP servers,
	// mounted read-only at CodexConfigAt.
	CodexConfigCopy, CodexConfigAt string
}

// prepareEvalTrial makes, on the host, a trial's copies of its tool's MCP
// configuration.
func prepareEvalTrial(in SandboxPlanInput) (SandboxEvalTrial, error) {
	var trial SandboxEvalTrial
	switch in.AgentKind {
	case "claude-code":
		at := filepath.Join(in.Home, ".claude.json")
		if in.ClaudeConfigExplicit {
			at = filepath.Join(in.ClaudeConfigDir, ".claude.json")
		}
		copied, err := blindCopy(in, at, "eval", "claude.json", func(raw []byte) ([]byte, error) {
			return trialClaudeJSON(raw, trialWorkDir(in.WorkDir))
		})
		if copied != "" {
			trial.ClaudeJSONCopy, trial.ClaudeJSONAt = copied, at
		}
		return trial, err
	case "codex":
		root := filepath.Join(in.Home, ".codex")
		if len(in.ToolState) > 0 {
			root = in.ToolState[0]
		}
		at := filepath.Join(root, "config.toml")
		copied, err := blindCopy(in, at, "eval", "config.toml", stripCodexConfig)
		if copied != "" {
			trial.CodexConfigCopy, trial.CodexConfigAt = copied, at
		}
		return trial, err
	}
	return trial, nil
}

// trialClaudeJSON is Claude Code's global settings file for a trial: none
// of the operator's MCP servers, at the top or in any project, and no
// githubRepoPaths; each project kept only as whether its folder is trusted,
// and workDir trusted. Legato trusts a session's folder in the real file
// (TrustWorkDir) only after this copy is made, and a copy that forgot every
// project's trust stopped each trial at Claude Code's "trust this folder?"
// dialog, with nobody there to answer it.
func trialClaudeJSON(raw []byte, workDir string) ([]byte, error) {
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(raw, &settings); err != nil {
		return nil, err
	}
	var projects map[string]map[string]json.RawMessage
	if p, ok := settings["projects"]; ok {
		if err := json.Unmarshal(p, &projects); err != nil {
			return nil, err
		}
	}
	for _, key := range claudeJSONContext {
		delete(settings, key)
	}
	trusted := map[string]map[string]bool{}
	for dir, project := range projects {
		if string(project["hasTrustDialogAccepted"]) == "true" {
			trusted[dir] = map[string]bool{"hasTrustDialogAccepted": true}
		}
	}
	if workDir != "" {
		trusted[workDir] = map[string]bool{"hasTrustDialogAccepted": true}
	}
	if len(trusted) > 0 {
		p, err := json.Marshal(trusted)
		if err != nil {
			return nil, err
		}
		settings["projects"] = p
	}
	return json.Marshal(settings)
}

// trialWorkDir is the folder a trial's Claude Code starts in, as it names
// it: the real path, which is what getcwd gives it inside the sandbox.
func trialWorkDir(dir string) string {
	if dir == "" {
		return ""
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return dir
	}
	return abs
}

// resolved is the trial's paths where they really are; nil for a session
// that is no trial's.
func (t *SandboxEvalTrial) resolved(real func(string) string) *SandboxEvalTrial {
	if t == nil {
		return nil
	}
	out := *t
	out.ClaudeJSONCopy, out.ClaudeJSONAt = real(t.ClaudeJSONCopy), real(t.ClaudeJSONAt)
	out.CodexConfigCopy, out.CodexConfigAt = real(t.CodexConfigCopy), real(t.CodexConfigAt)
	return &out
}

// evalTrialMounts puts a trial's copies over its tool's MCP configuration:
// the mount of the real ~/.claude.json is replaced by the copy's, and the
// copy of Codex's config.toml goes over the file inside its folder (deeper,
// so mounted after it).
func (b *planBuilder) evalTrialMounts() {
	trial := b.in.EvalTrial
	if trial == nil || b.in.Blind != nil {
		return
	}
	b.replaceFileMount(trial.ClaudeJSONCopy, trial.ClaudeJSONAt)
	if trial.CodexConfigCopy != "" && trial.CodexConfigAt != "" {
		b.mounts = append(b.mounts, sandbox.Mount{Kind: sandbox.ReadOnly, Path: trial.CodexConfigCopy, Dest: filepath.Clean(trial.CodexConfigAt)})
	}
	b.plan.Setenv[claudeAIMCPOff] = "false"
}

// replaceFileMount mounts copy read-write at at in place of the plan's
// mount of at itself, or beside the others when the plan has none.
func (b *planBuilder) replaceFileMount(copy, at string) {
	if copy == "" || at == "" {
		return
	}
	at = filepath.Clean(at)
	replacement := sandbox.Mount{Kind: sandbox.ReadWrite, Path: copy, Dest: at}
	for i, m := range b.mounts {
		if m.Dest == "" && filepath.Clean(m.Path) == at && (m.Kind == sandbox.ReadWrite || m.Kind == sandbox.ReadOnly) {
			b.mounts[i] = replacement
			return
		}
	}
	b.mounts = append(b.mounts, replacement)
}
