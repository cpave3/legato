package hooks

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// codexScripts pairs each Codex hook event with its installed script name
// and the activity state it reports. Empty activity means "clear".
var codexScripts = []struct {
	event    string
	script   string
	activity string
}{
	{"UserPromptSubmit", "legato-prompt-submit.sh", "working"},
	{"PostToolUse", "legato-post-tool-use.sh", "working"},
	{"PermissionRequest", "legato-permission-request.sh", "waiting"},
	{"Stop", "legato-stop.sh", ""},
}

// CodexAdapter implements the AIToolAdapter interface for the OpenAI Codex CLI.
type CodexAdapter struct {
	// reviewsOff leaves Legato's review packet out of its prompts.
	reviewsOff    bool
	legatoBin     string
	roleOverrides RolePromptOverrides
	roleSource    RolePromptSource
	launchArgs    []string
	// tiers maps tier names to extra launch args (typically the model
	// selector). Layered after launchArgs at LaunchCommand time so tier
	// args win on conflicts.
	tiers map[string][]string
	// nativeBridge starts sessions through `legato agent codex`, which gives
	// them a bridge to Legato beside their terminal.
	nativeBridge bool
	// mcpTools gives sessions Legato's MCP server, `legato mcp serve`.
	mcpTools bool
	// toolsPrompt tells a session's agent about those tools. Codex does not
	// pass an MCP server's own instructions to its model.
	toolsPrompt string
	// toolsPromptFor writes that guidance for a handed-off task's
	// branches; nil gives the ordinary guidance.
	toolsPromptFor func(base, given string, granted bool) string
	// flattenNamespaceTools names Codex model providers whose MCP tools must
	// be sent as plain functions: provider id → upstream base URL. The
	// adapter that does it is started by the session's launcher, from the
	// environment variable EnvVars writes.
	flattenNamespaceTools map[string]string
}

// CodexProvidersEnv is the environment variable that carries a Codex
// session's provider adapter map to its launcher: a JSON object of provider
// id to upstream base URL.
const CodexProvidersEnv = "LEGATO_CODEX_PROVIDERS"

// NewCodexAdapter creates a Codex adapter.
// legatoBin is the absolute path to the legato binary (resolved at install time).
func NewCodexAdapter(legatoBin string) *CodexAdapter {
	return &CodexAdapter{legatoBin: legatoBin}
}

// SetRoleOverrides configures user-supplied role prompts that take precedence
// over the built-in prompts.
func (a *CodexAdapter) SetRoleOverrides(overrides RolePromptOverrides) {
	a.roleOverrides = overrides
}

// SetLaunchArgs configures extra CLI flags appended to the `codex` invocation
// in LaunchCommand. Use to opt into Codex modes/flags consistently
// across all swarm participants using this adapter.
func (a *CodexAdapter) SetLaunchArgs(args []string) {
	a.launchArgs = args
}

// SetMCPTools gives the sessions the adapter launches Legato's own tools:
// LaunchCommand then defines `legato mcp serve` as an MCP server through
// configuration overrides, so nothing is written to the person's Codex
// config and a Codex started outside Legato is unaffected.
func (a *CodexAdapter) SetMCPTools(enabled bool) {
	a.mcpTools = enabled
}

// SetToolsPrompt sets what a session's agent is told about Legato's tools.
func (a *CodexAdapter) SetToolsPrompt(prompt string) {
	a.toolsPrompt = prompt
}

// SetToolsPromptFor sets how that guidance is written for a handed-off
// task's session: branches named after base (legato/<main task id>), on
// top of given when the work starts from a branch already pushed (else ""),
// whose pushes and draft pull requests granted says are already allowed.
func (a *CodexAdapter) SetToolsPromptFor(write func(base, given string, granted bool) string) {
	a.toolsPromptFor = write
}

// ToolsPromptFor implements service.BranchToolsPromptAdapter: ToolsPrompt
// written for a handed-off task's branches.
func (a *CodexAdapter) ToolsPromptFor(base, given string, granted bool) string {
	if a.ToolsPrompt() == "" || a.toolsPromptFor == nil {
		return a.ToolsPrompt()
	}
	return a.toolsPromptFor(base, given, granted)
}

// ToolsPrompt implements service.ToolsPromptAdapter: the guidance belongs in
// the launch prompt of a session that has the tools, and of no other.
func (a *CodexAdapter) ToolsPrompt() string {
	if !a.mcpTools {
		return ""
	}
	return a.toolsPrompt
}

// SetFlattenNamespaceTools configures the Codex model providers whose MCP
// tools must be sent as plain functions: providers that take the Responses
// API but drop its namespace tool type (LM Studio, llama.cpp), where Codex's
// namespace tools never reach the model. Each entry maps the provider id, as
// the operator's ~/.codex/config.toml defines it, to the upstream base URL
// the session's adapter forwards to; the launcher the native bridge starts
// overrides only that provider's base_url for the session. Nothing is
// written to the operator's file.
func (a *CodexAdapter) SetFlattenNamespaceTools(providers map[string]string) {
	a.flattenNamespaceTools = providers
}

// SetTiers configures named launch profiles that LaunchCommand appends based
// on the per-spawn tier argument. Args layer after the adapter's base
// launchArgs so a tier-specified flag (typically `--model`) wins.
func (a *CodexAdapter) SetTiers(tiers map[string][]string) {
	a.tiers = tiers
}

// SetNativeBridge chooses how sessions are started. On, the launch command is
// `legato agent codex -- <codex arguments>`: it brings up a Codex app server
// with Legato's bridge on it and attaches the Codex terminal UI to the same
// server, which gives Legato direct messages, interrupts, approvals and the
// native panel. Off, `codex` is started on its own and driven by send-keys.
func (a *CodexAdapter) SetNativeBridge(enabled bool) {
	a.nativeBridge = enabled
}

// BindsNativeEndpoint implements service.NativeBindingAdapter: a bridged
// session binds itself once its terminal has attached, so messages sent at
// launch wait for that rather than being typed into a tool still starting.
func (a *CodexAdapter) BindsNativeEndpoint() bool {
	return a.nativeBridge
}

// RoleSystemPrompt returns the system prompt for a swarm role.
func (a *CodexAdapter) RoleSystemPrompt(role string) string {
	return resolveRolePrompt(a.roleSource.or(a.roleOverrides), role, !a.reviewsOff)
}

// InterruptKeys implements the InterruptAdapter interface. Sending Escape
// to a Codex session aborts the agent's current turn so the urgent message
// can be processed immediately.
func (a *CodexAdapter) InterruptKeys() []string { return []string{"Escape"} }

// VoiceTrailingEnters implements the VoiceDeliveryAdapter interface. Codex
// requires a double Enter to submit input — a single Enter inserts a newline
// in the prompt buffer instead of dispatching the message.
func (a *CodexAdapter) VoiceTrailingEnters() int { return 2 }

// LaunchCommand returns the shell command that starts an interactive Codex
// session. When LEGATO_ROLE_PROMPT_FILE is set, the role prompt is injected
// as Codex developer instructions via `-c`. The brief is delivered separately
// by the agent service via a short send-keys pointer to the brief file.
func (a *CodexAdapter) LaunchCommand(env map[string]string, brief, model, tier string) string {
	_ = brief
	cmd := "codex"
	if a.nativeBridge {
		// The launcher takes Codex's own arguments after "--" and passes the
		// configuration among them to the session's app server as well.
		cmd = shellQuote(a.legatoBin) + " agent codex --"
	}
	if env["LEGATO_SESSION_POLICY"] == "resume" {
		cmd += " resume " + shellQuote(env["LEGATO_RESUME_SESSION_ID"])
	}
	if a.mcpTools {
		// Ahead of the person's own launch args, so an override of theirs for
		// the same server wins. Codex starts an MCP server with a short list
		// of variables; env_vars adds the ones the server finds its session by.
		server := "mcp_servers." + mcpServerName
		for _, override := range []string{
			server + ".command=" + tomlString(a.legatoBin),
			server + ".args=" + tomlStringArray(mcpServerArgs),
			server + ".env_vars=" + tomlStringArray(mcpServerEnv),
		} {
			cmd += " -c " + shellQuote(override)
		}
	}
	if _, ok := env["LEGATO_ROLE_PROMPT_FILE"]; ok && env["LEGATO_SESSION_POLICY"] != "resume" {
		cmd += ` -c developer_instructions="$(cat $LEGATO_ROLE_PROMPT_FILE)"`
	}
	if ownSandboxCannotNest(env) {
		// Codex's own sandbox is Seatbelt too, which cannot start inside
		// Legato's: every command it ran would fail. Legato's holds it.
		cmd += " -c " + shellQuote(`sandbox_mode="danger-full-access"`)
	}
	for _, arg := range a.launchArgs {
		cmd += " " + shellQuote(arg)
	}
	if model != "" {
		cmd += " --model " + shellQuote(model)
	}
	if tier != "" {
		args, ok := a.tiers[tier]
		if !ok || len(args) == 0 {
			// Steady-state validation rejects unknown tiers at propose-plan time;
			// this branch only triggers if a config rotation removed a tier still
			// referenced by a queued sub-task. Log so the silent fallback shows up
			// in operator logs.
			log.Printf("warn: adapter %q has no tier %q configured; spawning with base launch_args only", a.Name(), tier)
		}
		for _, arg := range args {
			cmd += " " + shellQuote(arg)
		}
	}
	return cmd
}

// PromptsOffArgs launches Codex without asking for approvals and without its
// own sandbox, for an agent nobody watches: Legato's sandbox holds it. They
// are configuration, which the native bridge's launcher also gives the
// session's app server.
func (a *CodexAdapter) PromptsOffArgs() []string {
	return []string{"-c", `approval_policy="never"`, "-c", `sandbox_mode="danger-full-access"`}
}

func (a *CodexAdapter) Name() string { return "codex" }

// TakesEngram implements service.EngramAdapter: the launch prompt goes in developer_instructions.
func (a *CodexAdapter) TakesEngram() bool { return true }

func (a *CodexAdapter) EnvVars(taskID, socketPath string) map[string]string {
	env := map[string]string{
		"LEGATO_TASK_ID": taskID,
	}
	// The provider map travels whole in the environment rather than on the
	// typed launch line, which a terminal truncates.
	if len(a.flattenNamespaceTools) > 0 {
		if providers, err := json.Marshal(a.flattenNamespaceTools); err == nil {
			env[CodexProvidersEnv] = string(providers)
		}
	}
	return env
}

// InstallHooks writes the Legato activity-update scripts into the Codex hooks
// directory and merges entries into the project's hooks.json.
func (a *CodexAdapter) InstallHooks(projectDir string) error {
	codexDir := filepath.Join(projectDir, ".codex")
	hooksDir := filepath.Join(codexDir, "hooks")
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		return fmt.Errorf("creating codex hooks directory: %w", err)
	}

	// Write hook scripts.
	for _, s := range codexScripts {
		path := filepath.Join(hooksDir, s.script)
		if err := os.WriteFile(path, []byte(agentStateScript(a.legatoBin, s.activity)), 0o755); err != nil {
			return fmt.Errorf("writing %s: %w", s.script, err)
		}
	}

	return a.mergeHooksJSON(codexDir, hooksDir)
}

// UninstallHooks removes the Legato-managed scripts from the Codex hooks
// directory and surgically removes only Legato entries from hooks.json.
func (a *CodexAdapter) UninstallHooks(projectDir string) error {
	codexDir := filepath.Join(projectDir, ".codex")
	hooksDir := filepath.Join(codexDir, "hooks")

	// Remove hook scripts.
	for _, s := range codexScripts {
		path := filepath.Join(hooksDir, s.script)
		_ = os.Remove(path)
	}

	// Clean up hooks.json.
	return a.unmergeHooksJSON(codexDir, hooksDir)
}

// codexHooksConfig is the top-level shape of Codex's hooks.json.
type codexHooksConfig struct {
	Hooks map[string][]codexMatcherGroup `json:"hooks"`
}

type codexMatcherGroup struct {
	Matcher string           `json:"matcher,omitempty"`
	Hooks   []codexHookEntry `json:"hooks,omitempty"`
}

type codexHookEntry struct {
	Type    string `json:"type"`
	Command string `json:"command"`
}

// mergeHooksJSON reads an existing hooks.json (if any), merges Legato entries
// into the "hooks" object, and writes it back. Existing non-Legato entries
// are preserved.
func (a *CodexAdapter) mergeHooksJSON(codexDir, hooksDir string) error {
	settingsPath := filepath.Join(codexDir, "hooks.json")

	var cfg codexHooksConfig
	if data, err := os.ReadFile(settingsPath); err == nil {
		if err := json.Unmarshal(data, &cfg); err != nil {
			return fmt.Errorf("parsing existing hooks.json: %w", err)
		}
	}
	if cfg.Hooks == nil {
		cfg.Hooks = make(map[string][]codexMatcherGroup)
	}

	for _, s := range codexScripts {
		scriptPath := filepath.Join(hooksDir, s.script)
		entry := codexHookEntry{Type: "command", Command: scriptPath}
		group := codexMatcherGroup{Hooks: []codexHookEntry{entry}}

		existing := cfg.Hooks[s.event]
		// Check if this exact script path is already present.
		found := false
		for i := range existing {
			for j := range existing[i].Hooks {
				if existing[i].Hooks[j].Command == scriptPath {
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if !found {
			cfg.Hooks[s.event] = append(existing, group)
		}
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshalling hooks.json: %w", err)
	}
	return os.WriteFile(settingsPath, data, 0o644)
}

// unmergeHooksJSON reads hooks.json and removes only Legato-managed entries
// (matched by script path). If the "hooks" object becomes empty, the file
// is deleted.
func (a *CodexAdapter) unmergeHooksJSON(codexDir, hooksDir string) error {
	settingsPath := filepath.Join(codexDir, "hooks.json")

	data, err := os.ReadFile(settingsPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("reading hooks.json: %w", err)
	}

	var cfg codexHooksConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return fmt.Errorf("parsing hooks.json: %w", err)
	}
	if cfg.Hooks == nil {
		return nil
	}

	for _, s := range codexScripts {
		scriptPath := filepath.Join(hooksDir, s.script)
		existing := cfg.Hooks[s.event]
		var filtered []codexMatcherGroup
		for _, g := range existing {
			var hookFiltered []codexHookEntry
			for _, h := range g.Hooks {
				if h.Command != scriptPath {
					hookFiltered = append(hookFiltered, h)
				}
			}
			if len(hookFiltered) > 0 {
				filtered = append(filtered, codexMatcherGroup{
					Matcher: g.Matcher,
					Hooks:   hookFiltered,
				})
			}
		}
		if len(filtered) > 0 {
			cfg.Hooks[s.event] = filtered
		} else {
			delete(cfg.Hooks, s.event)
		}
	}

	if len(cfg.Hooks) == 0 {
		_ = os.Remove(settingsPath)
		return nil
	}

	out, err := json.MarshalIndent(cfg, "", "  ")
	// codeeval-ignore lost-errors/error-to-success: cfg is a struct of strings and slices, which always marshals; on the impossible failure the file is left as it was
	if err != nil {
		return nil
	}
	return os.WriteFile(settingsPath, out, 0o644)
}

// SetReviews says whether agents are told to capture Legato's review tours
// and handoff packets (agents.reviews). On by default.
func (a *CodexAdapter) SetReviews(on bool) { a.reviewsOff = !on }

// NeedsReviewsPrompt implements service.ReviewsPromptAdapter: nothing in
// this tool's own prompts asks for a review tour, so the launch prompt does.
func (a *CodexAdapter) NeedsReviewsPrompt() bool { return true }

// agentStateScript is a hook script that reports one activity, whatever the
// payload says.
func agentStateScript(legatoBin, activity string) string {
	var b strings.Builder
	b.WriteString("#!/bin/sh\n")
	b.WriteString("# Generated by legato — do not edit manually.\n")
	b.WriteString("# Called by an AI tool's hook system to update agent activity state.\n\n")
	b.WriteString("# Consume the hook payload before the script can exit.\n")
	b.WriteString("cat >/dev/null\n\n")
	b.WriteString("# Only act inside Legato-spawned tmux sessions.\n")
	b.WriteString("[ -z \"$LEGATO_TASK_ID\" ] && exit 0\n")
	b.WriteString("[ -z \"$LEGATO_EXECUTION_ID\" ] && exit 1\n\n")
	b.WriteString(fmt.Sprintf("%s agent state \"$LEGATO_TASK_ID\" --execution-id \"$LEGATO_EXECUTION_ID\" --activity \"%s\" --working-dir \"$PWD\"\n", legatoBin, activity))
	b.WriteString("exit 0\n")
	return b.String()
}

// KnowledgeInLaunchPrompt implements service.KnowledgePromptAdapter: Codex
// does not pass the server's instructions to its model, so a session with
// Legato's tools is told of the knowledge base in its launch prompt.
func (a *CodexAdapter) KnowledgeInLaunchPrompt() bool { return a.mcpTools }

// SetRoleOverrideSource makes the adapter read its role prompt overrides
// from source at each launch, in place of SetRoleOverrides: overrides
// changed in Settings reach the next agent with no restart.
func (a *CodexAdapter) SetRoleOverrideSource(source RolePromptSource) {
	a.roleSource = source
}
