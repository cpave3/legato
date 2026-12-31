package hooks

import (
	"context"
	"log"
	"sync"
)

// AntigravityAdapter starts Google's Antigravity CLI (`agy`) for Legato
// agents and drives it over the Agent Client Protocol. The pane runs
// `legato agent acp --tool antigravity -- agy acp …`: Legato's bridge is the
// ACP client, agy its child. There are no hook scripts and no send-keys:
// the bridge reports what the agent does and delivers every message.
type AntigravityAdapter struct {
	reviewsOff    bool
	legatoBin     string
	command       string
	roleOverrides RolePromptOverrides
	roleSource    RolePromptSource
	launchArgs    []string
	tiers         map[string][]string
	models        []string
	modelsSource  func() []string
	modelLister   func(ctx context.Context) ([]LaunchModelOption, error)
	modelCacheMu  sync.Mutex
	modelCache    *agyModelCacheEntry
	// mcpTools gives sessions Legato's MCP server among their mcpServers.
	mcpTools       bool
	toolsPrompt    string
	toolsPromptFor func(base, given string, granted bool) string
}

// NewAntigravityAdapter creates an Antigravity adapter. command is the agy
// executable, an absolute path where one was found.
func NewAntigravityAdapter(legatoBin, command string) *AntigravityAdapter {
	if command == "" {
		command = "agy"
	}
	return &AntigravityAdapter{legatoBin: legatoBin, command: command}
}

func (a *AntigravityAdapter) Name() string { return "antigravity" }

// TakesEngram implements service.EngramAdapter: agy takes the launch prompt as its system prompt (the bridge's session/new), and `legato agent acp` passes the session's environment to agy and the commands it runs.
func (a *AntigravityAdapter) TakesEngram() bool { return true }

// Command is the agy executable the adapter launches.
func (a *AntigravityAdapter) Command() string { return a.command }

// SetReviews says whether Legato's review packet belongs in its prompts.
func (a *AntigravityAdapter) SetReviews(on bool) { a.reviewsOff = !on }

func (a *AntigravityAdapter) SetRoleOverrides(overrides RolePromptOverrides) {
	a.roleOverrides = overrides
}

// SetLaunchArgs adds arguments to `agy acp` (such as --disable-telemetry).
func (a *AntigravityAdapter) SetLaunchArgs(args []string) { a.launchArgs = args }

// SetTiers configures named launch profiles: arguments for `agy acp`, or
// --model/--mode, which the bridge applies as the session opens.
func (a *AntigravityAdapter) SetTiers(tiers map[string][]string) { a.tiers = tiers }

// SetMCPTools gives the sessions Legato's own tools: the bridge names
// `legato mcp serve` among the session's mcpServers.
func (a *AntigravityAdapter) SetMCPTools(enabled bool) { a.mcpTools = enabled }

func (a *AntigravityAdapter) SetToolsPrompt(prompt string) { a.toolsPrompt = prompt }

func (a *AntigravityAdapter) SetToolsPromptFor(write func(base, given string, granted bool) string) {
	a.toolsPromptFor = write
}

// ToolsPrompt implements service.ToolsPromptAdapter. Whether agy passes an
// MCP server's instructions to its model is not documented, so the
// guidance goes in the launch prompt, as for Codex.
func (a *AntigravityAdapter) ToolsPrompt() string {
	if !a.mcpTools {
		return ""
	}
	return a.toolsPrompt
}

// ToolsPromptFor implements service.BranchToolsPromptAdapter.
func (a *AntigravityAdapter) ToolsPromptFor(base, given string, granted bool) string {
	if a.ToolsPrompt() == "" || a.toolsPromptFor == nil {
		return a.ToolsPrompt()
	}
	return a.toolsPromptFor(base, given, granted)
}

// KnowledgeInLaunchPrompt implements service.KnowledgePromptAdapter.
func (a *AntigravityAdapter) KnowledgeInLaunchPrompt() bool { return a.mcpTools }

// NeedsReviewsPrompt implements service.ReviewsPromptAdapter.
func (a *AntigravityAdapter) NeedsReviewsPrompt() bool { return true }

// BindsNativeEndpoint implements service.NativeBindingAdapter: the bridge
// binds itself as it starts, and every message goes through it.
func (a *AntigravityAdapter) BindsNativeEndpoint() bool { return true }

// RoleSystemPrompt returns the system prompt for a swarm role.
func (a *AntigravityAdapter) RoleSystemPrompt(role string) string {
	return resolveRolePrompt(a.roleSource.or(a.roleOverrides), role, !a.reviewsOff)
}

// PromptsOffArgs launches agy without asking for permission, for an agent
// nobody watches: Legato's sandbox holds it.
func (a *AntigravityAdapter) PromptsOffArgs() []string {
	return []string{"--dangerously-skip-permissions"}
}

func (a *AntigravityAdapter) EnvVars(taskID, socketPath string) map[string]string {
	return map[string]string{"LEGATO_TASK_ID": taskID}
}

// HooksBundle implements service.HooksAdapter: the bridge runs the managed
// hooks at the session's start and each clean turn end (LEG-979).
func (a *AntigravityAdapter) HooksBundle(root string, events map[string]int, env map[string]string) (string, error) {
	return acpHooksBundle(a.Name(), root, events, env)
}

// InstallHooks does nothing: the bridge reports the agent's state.
func (a *AntigravityAdapter) InstallHooks(string) error { return nil }

// UninstallHooks does nothing: nothing was installed.
func (a *AntigravityAdapter) UninstallHooks(string) error { return nil }

// bridgeFlags are arguments of `legato agent acp`; the rest of a tier's
// arguments are agy's own.
var bridgeFlags = map[string]bool{"--model": true, "--mode": true}

// LaunchCommand returns the line that starts the session in its pane. The
// role prompt is the bridge's to give (agy takes it in session/new's
// _meta); the brief reaches the agent as its first message, over the
// bridge. agy's own --sandbox is never added: it cannot nest in Legato's.
func (a *AntigravityAdapter) LaunchCommand(env map[string]string, brief, model, tier string) string {
	_ = brief
	cmd := shellQuote(a.legatoBin) + " agent acp --tool antigravity"
	if _, ok := env["LEGATO_ROLE_PROMPT_FILE"]; ok && env["LEGATO_SESSION_POLICY"] != "resume" {
		cmd += ` --system-prompt-file "$LEGATO_ROLE_PROMPT_FILE"`
	}
	if a.mcpTools {
		cmd += " --mcp"
	}
	// A tier's --model comes after the role's, and wins.
	var agentArgs []string
	chosen := map[string]string{}
	add := func(args []string) {
		for index := 0; index < len(args); index++ {
			if bridgeFlags[args[index]] && index+1 < len(args) {
				chosen[args[index]] = args[index+1]
				index++
				continue
			}
			agentArgs = append(agentArgs, args[index])
		}
	}
	if model != "" {
		add([]string{"--model", model})
	}
	if tier != "" {
		args, ok := a.tiers[tier]
		if !ok || len(args) == 0 {
			log.Printf("warn: adapter %q has no tier %q configured; spawning with base launch_args only", a.Name(), tier)
		}
		add(args)
	}
	for _, flag := range []string{"--model", "--mode"} {
		if value, ok := chosen[flag]; ok {
			cmd += " " + flag + " " + shellQuote(value)
		}
	}
	baseArgs := a.launchArgs
	if model != "" {
		baseArgs = stripModelFlags(baseArgs)
	}
	cmd += " -- " + shellQuote(a.command) + " acp"
	for _, arg := range append(append([]string(nil), baseArgs...), agentArgs...) {
		cmd += " " + shellQuote(arg)
	}
	return cmd
}

// SetRoleOverrideSource makes the adapter read its role prompt overrides
// from source at each launch, in place of SetRoleOverrides: overrides
// changed in Settings reach the next agent with no restart.
func (a *AntigravityAdapter) SetRoleOverrideSource(source RolePromptSource) {
	a.roleSource = source
}
