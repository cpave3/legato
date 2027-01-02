package hooks

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// PiSkillsDirEnv tells Legato's embedded Pi extension where the session's
// Legato-managed skills live so resources_discover exposes them as skill:<name>.
const PiSkillsDirEnv = "LEGATO_PI_SKILLS_DIR"

// PiAdapter starts the Pi coding agent (`pi --mode rpc`) under Legato's native
// RPC bridge (`legato agent pi`). There are no hook scripts and no send-keys:
// the bridge reports activity, tool calls, usage, and session identity, and
// delivers every message directly over Pi's RPC protocol.
type PiAdapter struct {
	quaver         bool
	quaverDir      string
	reviewsOff     bool
	legatoBin      string
	command        string
	modDir         string
	roleOverrides  RolePromptOverrides
	roleSource     RolePromptSource
	launchArgs     []string
	tiers          map[string][]string
	mcpTools       bool
	toolsPrompt    string
	toolsPromptFor func(base, given string, granted bool) string
	models         []string
	modelsSource   func() []string
	readFile       func(string) ([]byte, error)
	getenv         func(string) string
}

// NewPiAdapter creates a Pi adapter. command is the pi executable, an absolute
// path where one was found.
func NewPiAdapter(legatoBin, command string) *PiAdapter {
	if command == "" {
		command = "pi"
	}
	return &PiAdapter{legatoBin: legatoBin, command: command}
}

// Quaver uses the same Pi installation, configuration and RPC launch contract.
// Copy the configured adapter so plain Pi never inherits its extra extension.
func (a PiAdapter) Quaver(dir string) *PiAdapter {
	a.quaver = true
	a.quaverDir = dir
	return &a
}

func (a *PiAdapter) Name() string {
	if a.quaver {
		return "quaver"
	}
	return "pi"
}

// SupportsEvalSession advertises settled-turn controls through the native bridge.
func (a *PiAdapter) SupportsEvalSession() bool { return true }

func (a *PiAdapter) ValidateLaunch(context.Context, string, []string) error {
	if !a.quaver {
		return nil
	}
	for _, dir := range []string{a.modDir, a.quaverDir} {
		if dir == "" {
			return fmt.Errorf("Quaver requires both bundled Pi extensions")
		}
		if info, err := os.Stat(filepath.Join(dir, "index.ts")); err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("Quaver extension unavailable in %s", dir)
		}
	}
	return nil
}

// Command is the pi executable the adapter launches.
func (a *PiAdapter) Command() string { return a.command }

// SetModDir sets the folder containing Legato's installed Pi extension (`index.ts`).
func (a *PiAdapter) SetModDir(dir string) { a.modDir = dir }

// SetReviews says whether Legato's review packet belongs in its prompts.
func (a *PiAdapter) SetReviews(on bool) { a.reviewsOff = !on }

func (a *PiAdapter) SetRoleOverrides(overrides RolePromptOverrides) {
	a.roleOverrides = overrides
}

// SetRoleOverrideSource makes the adapter read its role prompt overrides
// from source at each launch, in place of SetRoleOverrides.
func (a *PiAdapter) SetRoleOverrideSource(source RolePromptSource) {
	a.roleSource = source
}

// SetLaunchArgs adds arguments to `pi --mode rpc`.
func (a *PiAdapter) SetLaunchArgs(args []string) { a.launchArgs = args }

// SetTiers configures named launch profiles appended after base launchArgs.
func (a *PiAdapter) SetTiers(tiers map[string][]string) { a.tiers = tiers }

// SetMCPTools gives sessions Legato's MCP server through the embedded Pi extension.
func (a *PiAdapter) SetMCPTools(enabled bool) { a.mcpTools = enabled }

func (a *PiAdapter) SetToolsPrompt(prompt string) { a.toolsPrompt = prompt }

func (a *PiAdapter) SetToolsPromptFor(write func(base, given string, granted bool) string) {
	a.toolsPromptFor = write
}

// ToolsPrompt implements service.ToolsPromptAdapter.
func (a *PiAdapter) ToolsPrompt() string {
	if !a.mcpTools {
		return ""
	}
	return a.toolsPrompt
}

// ToolsPromptFor implements service.BranchToolsPromptAdapter.
func (a *PiAdapter) ToolsPromptFor(base, given string, granted bool) string {
	if a.ToolsPrompt() == "" || a.toolsPromptFor == nil {
		return a.ToolsPrompt()
	}
	return a.toolsPromptFor(base, given, granted)
}

// KnowledgeInLaunchPrompt implements service.KnowledgePromptAdapter.
func (a *PiAdapter) KnowledgeInLaunchPrompt() bool { return a.mcpTools }

// NeedsReviewsPrompt implements service.ReviewsPromptAdapter.
func (a *PiAdapter) NeedsReviewsPrompt() bool { return true }

// BindsNativeEndpoint implements service.NativeBindingAdapter: the bridge
// binds itself as it starts, and every message goes through it.
func (a *PiAdapter) BindsNativeEndpoint() bool { return true }

// TakesEngram implements service.EngramAdapter: Pi takes the launch prompt via
// --append-system-prompt on fresh sessions, and inherits the session environment.
func (a *PiAdapter) TakesEngram() bool { return true }

// ToolCallStream implements service.ToolCallStreamAdapter: Pi's RPC stream
// emits tool_execution_start/end events which the bridge reports to Legato.
func (a *PiAdapter) ToolCallStream() bool { return true }

// RoleSystemPrompt returns the system prompt for a swarm role.
func (a *PiAdapter) RoleSystemPrompt(role string) string {
	return resolveRolePrompt(a.roleSource.or(a.roleOverrides), role, !a.reviewsOff)
}

// PromptsOffArgs launches Pi without interactive trust prompts for unattended
// runs, without silently trusting untrusted project resources (`--no-approve`).
func (a *PiAdapter) PromptsOffArgs() []string {
	return []string{"--no-approve"}
}

func (a *PiAdapter) EnvVars(taskID, socketPath string) map[string]string {
	return map[string]string{"LEGATO_TASK_ID": taskID}
}

// SkillsBundle creates root/legato-skills/skills and sets PiSkillsDirEnv so
// Legato's embedded extension discovers those skills via resources_discover.
func (a *PiAdapter) SkillsBundle(root string, env map[string]string) (string, error) {
	bundle := filepath.Join(root, SkillsBundleName)
	dir, err := makeSkillsDir(bundle)
	if err != nil {
		return "", err
	}
	env[PiSkillsDirEnv] = dir
	return dir, nil
}

// SkillCommand formats an invocation of a Pi skill (`/skill:<name> <args>`).
func (a *PiAdapter) SkillCommand(name, args string) string {
	return slashCommand("skill:"+name, args)
}

// HooksBundle implements service.HooksAdapter: the Pi bridge runs managed
// hooks at session_start and stop.
func (a *PiAdapter) HooksBundle(root string, events map[string]int, env map[string]string) (string, error) {
	return acpHooksBundle(a.Name(), root, events, env)
}

// InstallHooks does nothing: the bridge reports the agent's state.
func (a *PiAdapter) InstallHooks(string) error { return nil }

// UninstallHooks does nothing: nothing was installed.
func (a *PiAdapter) UninstallHooks(string) error { return nil }

// LaunchCommand returns the shell command that starts the Pi bridge in its pane.
// Fresh launches pass --system-prompt-file when LEGATO_ROLE_PROMPT_FILE is set;
// resume omits it so onboarding instructions are not replayed.
func (a *PiAdapter) LaunchCommand(env map[string]string, brief, model, tier string) string {
	_ = brief
	cmd := shellQuote(a.legatoBin) + " agent pi"
	if _, ok := env["LEGATO_ROLE_PROMPT_FILE"]; ok && env["LEGATO_SESSION_POLICY"] != "resume" {
		cmd += ` --system-prompt-file "$LEGATO_ROLE_PROMPT_FILE"`
	}
	if a.mcpTools {
		cmd += " --mcp"
	}
	if a.modDir != "" {
		cmd += " --extension " + shellQuote(filepath.Join(a.modDir, "index.ts"))
	}
	cmd += " -- " + shellQuote(a.command) + " --mode rpc"
	if a.quaver && a.quaverDir != "" {
		cmd += " -e " + shellQuote(filepath.Join(a.quaverDir, "index.ts"))
	}
	launchArgs := a.launchArgs
	if model != "" {
		launchArgs = stripPiModelFlags(launchArgs)
	}
	for _, arg := range launchArgs {
		cmd += " " + shellQuote(arg)
	}
	if model != "" {
		cmd += " --model " + shellQuote(model)
	}
	if tier != "" {
		args, ok := a.tiers[tier]
		if !ok || len(args) == 0 {
			log.Printf("warn: adapter %q has no tier %q configured; spawning with base launch_args only", a.Name(), tier)
		}
		for _, arg := range args {
			cmd += " " + shellQuote(arg)
		}
	}
	return cmd
}

func stripPiModelFlags(args []string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--model" || arg == "-m" {
			if i+1 < len(args) {
				i++
			}
			continue
		}
		if strings.HasPrefix(arg, "--model=") || strings.HasPrefix(arg, "-m=") {
			continue
		}
		out = append(out, arg)
	}
	return out
}
