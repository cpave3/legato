package service

import (
	"context"
	"fmt"
	"sort"
)

// AIToolAdapter abstracts an AI tool integration (Claude Code, Aider, etc.).
type AIToolAdapter interface {
	// Name returns the adapter's unique identifier (e.g., "claude-code").
	Name() string
	// InstallHooks configures the tool's hook system in the given project directory.
	InstallHooks(projectDir string) error
	// UninstallHooks removes previously installed hooks from the project directory.
	UninstallHooks(projectDir string) error
	// EnvVars returns environment variables to inject into tmux sessions.
	EnvVars(taskID, socketPath string) map[string]string
}

// RolePromptingAdapter is an optional capability adapters can implement to
// supply role-specific system prompts for swarm agents. The agent service
// performs an interface assertion at spawn time — adapters that don't implement
// this interface skip prompt injection.
type RolePromptingAdapter interface {
	// RoleSystemPrompt returns a system prompt for the given swarm role label
	// (e.g. "conductor", "worker", or any project-defined free-form name).
	// Unknown roles SHOULD return an empty string.
	RoleSystemPrompt(role string) string
}

// PromptsOffAdapter is an optional capability of an adapter whose tool can
// be launched with its own permission prompts off, for an agent nobody
// watches (AgentSpawnOptions.Unattended, a handed-off task's). The agent
// service adds the arguments to the launch command only for such an agent,
// which always runs in Legato's sandbox.
type PromptsOffAdapter interface {
	PromptsOffArgs() []string
}

// LaunchCommandAdapter is an optional capability adapters can implement to
// supply the shell command that starts the AI tool inside a freshly-spawned
// tmux session. When implemented, the agent service auto-launches the tool by
// running the command via `tmux send-keys` after session creation. Adapters
// that do not implement this interface leave the session at a shell prompt.
type LaunchCommandAdapter interface {
	// LaunchCommand returns the single-line shell command that, when sent to
	// the agent's tmux session, starts the AI tool with the role's system
	// prompt applied. The brief argument carries the per-worker initial
	// brief; adapters MAY embed it in the command line or MAY return an empty
	// string here and rely on the agent service delivering the brief as a
	// separate send-keys call after the tool has booted.
	//
	// Model is a direct role-level model selector. Tier names an adapter launch
	// profile and is applied after model, so an explicit tier remains final.
	//
	// Adapters that don't want to auto-launch SHOULD return an empty string.
	LaunchCommand(env map[string]string, brief, model, tier string) string
}

// SandboxLaunchCommandAdapter keeps a host-only bootstrap outside the sandbox
// prefix while placing the tool and its arguments inside it.
type SandboxLaunchCommandAdapter interface {
	LaunchCommandAdapter
	LaunchCommandWithSandbox(env map[string]string, brief, model, tier, sandboxPrefix string) string
}

// SessionLaunchValidator rejects configured arguments that override an exact
// conversation selector or the saved workspace before a terminal is started.
type SessionLaunchValidator interface {
	ValidateSessionLaunch(policy, tier string) error
}

// LaunchValidator checks required host capabilities before a spawn has any
// terminal or execution side effects. It is also called for ephemeral agents.
type LaunchValidator interface {
	ValidateLaunch(ctx context.Context, tier string, extraArgs []string) error
}

// LaunchSelfKickoff is an optional adapter capability for tools whose launch
// command itself constitutes the first user turn — e.g. Chimera's `--prompt`
// flag treats its value as the initial user message rather than as system
// context. For such adapters, the agent service skips the post-launch
// "read your brief" send-keys to avoid sending a redundant second user turn.
//
// Adapters that don't implement this interface (or that return false) get
// the default behavior: launch + post-launch kickoff send-keys.
type LaunchSelfKickoff interface {
	// LaunchIsSelfKickoff reports whether the adapter's launch command
	// already serves as the first user turn for the agent.
	LaunchIsSelfKickoff() bool
}

// RolePromptPreambleAdapter is an optional adapter capability for tools that
// need a tool-specific note prepended to every role prompt. Use this for
// quirks that the agent must know about regardless of which role it's
// playing — for example, Chimera workers running in sandbox mode need to
// invoke legato CLI / read legato env vars in host mode rather than sandbox
// mode, otherwise the calls fail silently.
//
// The preamble is written to the role prompt file ahead of the role-specific
// content, so the agent sees it as part of its standing instructions.
type RolePromptPreambleAdapter interface {
	// RolePromptPreamble returns adapter-specific guidance prepended to the
	// role prompt file. Return empty string for no preamble.
	RolePromptPreamble() string
}

// GeneralPromptAdapter is an optional adapter capability for tools whose
// launch is self-kickoff (e.g. Chimera's --prompt) but which need an initial
// user turn even for plain, non-swarm spawns. The returned prompt becomes the
// agent's first message; it must NOT reference swarm-only concepts (briefs,
// sub-task IDs, `legato swarm` verbs) since a plain spawn has none of those.
// Return empty string to launch with no injected first message.
type GeneralPromptAdapter interface {
	GeneralPrompt() string
}

// ReviewsPromptAdapter is an optional adapter capability for tools whose
// agents learn of Legato's review tours only from the launch prompt: nothing
// in the tool's own prompts asks for one. While agents.reviews is on, a
// plain spawn's launch prompt then asks for a tour at the end of the work.
type ReviewsPromptAdapter interface {
	NeedsReviewsPrompt() bool
}

// ToolsPromptAdapter is an optional adapter capability for tools whose
// sessions are given Legato's own tools (`legato mcp serve`) but whose model
// is not told about them by the tool itself: it does not pass an MCP server's
// instructions on. ToolsPrompt returns the text that says the tools exist and
// when to use them without being asked. The agent service adds it to the
// prompt every launch injects, whatever the session's role, so a session that
// had no launch prompt gets one. Return empty string when there is nothing to
// add: the session gets no tools.
type ToolsPromptAdapter interface {
	ToolsPrompt() string
}

// BranchToolsPromptAdapter is a ToolsPromptAdapter whose guidance can name a
// handed-off task's branches: base (legato/<main task id>) and new branches
// base-<a few words>, given (the pushed branch the work starts from, "" for
// a new branch), which granted says the session may already push and open
// draft pull requests from. The agent service uses it for a spawn with
// AgentSpawnOptions.Branches.
type BranchToolsPromptAdapter interface {
	ToolsPromptFor(base, given string, granted bool) string
}

// KnowledgePromptAdapter is an optional adapter capability for tools whose
// sessions have Legato's knowledge tools but whose model is not given the
// MCP server's instructions, where the knowledge guidance otherwise goes:
// Codex with its MCP tools on, and a legacy Chimera given Legato's server
// with --mcp-config. KnowledgeInLaunchPrompt says whether the agent service
// adds AgentServiceOptions.KnowledgeGuidance to the launch prompt. An
// adapter without it (Claude Code, a mod-enabled Chimera) counts as false.
type KnowledgePromptAdapter interface {
	KnowledgeInLaunchPrompt() bool
}

// PathGrantingAdapter is an adapter whose tool can be granted files and
// folders on its command line, as Chimera can with --add-read-path and
// --add-write-path. PathGrantFlags returns what to append to the launch
// command, shell-quoted, starting with a space; read and write are absolute
// paths, and a path to write is not also in read.
type PathGrantingAdapter interface {
	PathGrantFlags(read, write []string) string
}

// WorkspaceTrustAdapter is an adapter whose tool asks the person to trust a
// folder before it works there, as Claude Code does. The agent service calls
// TrustWorkDir with the session's environment and working directory before it
// types the launch command, so the tool starts without asking and a sandbox,
// which mounts the tool's state as it is when it starts, sees the trust. An
// error is logged and the launch goes on: the tool then asks, as before.
type WorkspaceTrustAdapter interface {
	TrustWorkDir(env map[string]string, dir string) error
}

// NativeBindingAdapter is an optional capability for adapters whose sessions
// bind a native endpoint on their own shortly after launch (Claude Code, once
// the Legato mod has started its bridge). The agent service then holds the
// messages it sends at launch until that endpoint is bound and delivers them
// over it, instead of typing them into a tool that is still starting up.
type NativeBindingAdapter interface {
	// BindsNativeEndpoint reports whether sessions launched by this adapter
	// are expected to bind a native endpoint.
	BindsNativeEndpoint() bool
}

// SubagentReportingAdapter is an optional capability for adapters whose
// sessions report their sub-agents' starts and ends to Legato (Claude Code
// with its state plugin, Chimera with the Legato mod). An execution records
// it (store.Execution.SubagentTelemetry), so a report can say whether a
// task's sub-agent time is complete. See docs/ai/database.md § Sub-agent time.
type SubagentReportingAdapter interface {
	ReportsSubagents() bool
}

// reportsSubagents is whether sessions an adapter launches report their
// sub-agents.
func reportsSubagents(adapter AIToolAdapter) bool {
	reporter, ok := adapter.(SubagentReportingAdapter)
	return ok && reporter.ReportsSubagents()
}

// InterruptAdapter is an optional capability adapters implement to describe
// which tmux key names should be sent before an urgent message in order to
// abort the agent's current turn. Adapters that don't implement this
// interface or return nil/empty skip the pre-message interrupt; the urgent
// flag falls back to regular delivery.
type InterruptAdapter interface {
	// InterruptKeys returns the tmux key names to send before the message.
	// Example: []string{"Escape"}. Each key is sent in order with a short
	// gap between them, matching SendKeysLine timing.
	InterruptKeys() []string
}

// VoiceDeliveryAdapter is an optional capability adapters implement to
// specify how many Enter key presses should follow transcribed text when
// voice dictation delivers a message to the agent's tmux pane. Adapters
// that don't implement this interface use the default of 1 Enter. Use this
// for agents like Codex that require a double Enter to submit input.
type VoiceDeliveryAdapter interface {
	// VoiceTrailingEnters returns the number of Enter key presses to send
	// after the transcribed text body. 1 is the default; 2 is used by
	// adapters where a single Enter inserts a newline rather than submitting.
	VoiceTrailingEnters() int
}

// AdapterRegistry holds registered AI tool adapters.
type AdapterRegistry struct {
	adapters map[string]AIToolAdapter
}

// NewAdapterRegistry creates an empty adapter registry.
func NewAdapterRegistry() *AdapterRegistry {
	return &AdapterRegistry{adapters: make(map[string]AIToolAdapter)}
}

// Register adds an adapter to the registry.
func (r *AdapterRegistry) Register(a AIToolAdapter) {
	r.adapters[a.Name()] = a
}

// Get returns the adapter with the given name, or an error if not found.
func (r *AdapterRegistry) Get(name string) (AIToolAdapter, error) {
	a, ok := r.adapters[name]
	if !ok {
		return nil, fmt.Errorf("unknown AI tool adapter: %q", name)
	}
	return a, nil
}

// List returns the names of all registered adapters, sorted alphabetically.
func (r *AdapterRegistry) List() []string {
	names := make([]string, 0, len(r.adapters))
	for name := range r.adapters {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
