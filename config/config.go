package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Jira                   JiraConfig               `yaml:"jira"`
	Burnlite               BurnliteConfig           `yaml:"burnlite"`
	Board                  BoardConfig              `yaml:"board"`
	Theme                  string                   `yaml:"theme"`
	Icons                  string                   `yaml:"icons"` // "unicode" (default) or "nerdfonts"
	Editor                 string                   `yaml:"editor"`
	Keybindings            KeybindingsConfig        `yaml:"keybindings"`
	DB                     DBConfig                 `yaml:"db"`
	DataDir                string                   `yaml:"data_dir"`
	Agents                 AgentsConfig             `yaml:"agents"`
	Work                   WorkConfig               `yaml:"work"`
	GitHub                 GitHubConfig             `yaml:"github"`
	Web                    WebConfig                `yaml:"web"`
	Notifications          NotificationsConfig      `yaml:"notifications"`
	Workspaces             []WorkspaceConfig        `yaml:"workspaces"`
	DefaultWorkspace       string                   `yaml:"default_workspace"`
	DefaultImportWorkspace string                   `yaml:"default_import_workspace"`
	Swarm                  SwarmConfig              `yaml:"swarm"`
	Adapters               map[string]AdapterConfig `yaml:"adapters"`
	Macros                 []Macro                  `yaml:"macros"`
	Voice                  VoiceConfig              `yaml:"voice"`
	Worktrees              WorktreesConfig          `yaml:"worktrees"`
	Groups                 GroupsConfig             `yaml:"groups"`
	Workflows              WorkflowsConfig          `yaml:"workflows"`
	Repositories           []RepositoryConfig       `yaml:"repositories"`
	// PullRequests is whether agents open pull requests as drafts or
	// ready for review, by repository.
	PullRequests PullRequestsConfig `yaml:"pull_requests"`
	// RepositoryCache is Legato's own clones of GitHub repositories, which
	// jobs check out from.
	RepositoryCache RepositoryCacheConfig `yaml:"repository_cache"`
	Resources       []ResourceConfig      `yaml:"resources"`
	// Credentials agents can ask for, and where Legato keeps its own secrets.
	Credentials []CredentialConfig `yaml:"credentials"`
	Secrets     SecretsConfig      `yaml:"secrets"`
	// CredentialSources are vaults whose items are credentials, each with
	// the source's rules, read again while Legato runs.
	CredentialSources []CredentialSourceConfig `yaml:"credential_sources"`
	// ApprovalDevices are the devices that sign approval decisions.
	ApprovalDevices ApprovalDevicesConfig `yaml:"approval_devices"`
	// CredentialChannels are where agents reach credentials without holding them.
	CredentialChannels CredentialChannelsConfig `yaml:"credential_channels"`
	Learning           LearningConfig           `yaml:"learning"`
	// Knowledge is the knowledge base agents and workflows read and write.
	// See docs/ai/knowledge.md.
	Knowledge      KnowledgeConfig `yaml:"knowledge"`
	SSHAgentSocket string          `yaml:"ssh_agent_socket"`
	Manticore      ManticoreConfig `yaml:"manticore"`
	// Integrations are optional connections to services outside Legato.
	Integrations IntegrationsConfig `yaml:"integrations"`
	// ReviewPasses are a worker's review loop for make-a-change handoffs.
	ReviewPasses ReviewPassesConfig `yaml:"review_passes"`
	// Evals are how evals run here. See docs/ai/evals.md.
	Evals EvalsConfig `yaml:"evals"`
	// Updates is how this Legato takes new releases.
	Updates UpdatesConfig `yaml:"updates"`
	// CodeEval is how this Legato keeps CodeEval, its managed hook, plugin
	// and skill. See docs/ai/updates.md § CodeEval.
	CodeEval CodeEvalConfig `yaml:"codeeval"`
	// Usage is reading the Claude and Codex subscriptions' usage limits.
	// See docs/ai/usage.md.
	Usage          UsageConfig     `yaml:"usage"`
	ClaudeAccounts []ClaudeAccount `yaml:"claude_accounts"`
	// Reeve is the agent of this Legato itself.
	Reeve ReeveConfig `yaml:"reeve"`
	// Engram is whether agents can be started as engrams. See
	// docs/ai/engram.md.
	Engram EngramConfig `yaml:"engram"`

	// Skills is where Legato finds the skills it gives agents. See
	// docs/ai/skills.md.
	Skills SkillsConfig `yaml:"skills"`

	// ManagedHooks is where Legato finds the managed hooks it gives
	// agents. See docs/ai/managed-hooks.md.
	ManagedHooks ManagedHooksConfig `yaml:"managed_hooks"`
	// Plugins is where Legato finds its plugins. See docs/ai/plugins.md.
	Plugins PluginsConfig `yaml:"plugins"`
	// Designs is the design canvases agents submit to tasks. See
	// docs/ai/designs.md.
	Designs DesignsConfig `yaml:"designs"`

	// pins are the dotted keys config.yaml gives a value (Pinned).
	pins map[string]bool
	// lines are the lines of config.yaml those keys, and its list
	// entries, are on (FileLine, FileEntryLine).
	lines map[string]int
	// fileEntries are the names of each entry list's entries the file
	// gives (PinnedEntry).
	fileEntries map[string][]string
}

// DesignsConfig is where the design content origin listens: the second
// listener that serves design files, so a design's code never shares an
// origin with Legato.
type DesignsConfig struct {
	// ContentAddr is host:port or :port. Empty, the web port + 1 on every
	// interface the web server listens on.
	ContentAddr string `yaml:"content_addr"`
}

// DesignContentAddr is where the design content origin listens for a web
// server on webPort: designs.content_addr, else the next port.
func DesignContentAddr(cfg *Config, webPort string) string {
	if cfg.Designs.ContentAddr != "" {
		return cfg.Designs.ContentAddr
	}
	port, err := strconv.Atoi(webPort)
	if err != nil || port < 1 || port >= 65535 {
		return ""
	}
	return ":" + strconv.Itoa(port+1)
}

// ManticoreConfig names the Manticore instance that Claude Code sessions
// report their usage to. Claude Code's requests go straight to its provider,
// so Manticore cannot see them as a proxy; with a URL set, Legato loads a mod
// into each Claude Code session it launches that reports token counts after
// the fact. Unset, nothing is installed or sent.
type ManticoreConfig struct {
	// URL is the instance's base address, e.g. http://192.168.1.220:3456.
	URL string `yaml:"url"`
	// APIKey is the key of the Manticore Client the usage is attributed to.
	APIKey string `yaml:"api_key"`
}

// LearningConfig controls opt-in learning automation and its bounded inputs.
type LearningConfig struct {
	Enabled           bool     `yaml:"enabled"`
	PromptEnabled     bool     `yaml:"prompt_enabled"`
	TransitionColumns []string `yaml:"transition_columns"`
	CuratorAdapter    string   `yaml:"curator_adapter"`
	CuratorTier       string   `yaml:"curator_tier"`
	CuratorWorkingDir string   `yaml:"curator_working_dir"`
	PacketMaxItems    int      `yaml:"packet_max_items"`
	PacketMaxBytes    int      `yaml:"packet_max_bytes"`
	// ReflectionTimeout and ReflectionRetries are reserved for future
	// reflection execution policy. They are validated but currently no-ops.
	ReflectionTimeout string `yaml:"reflection_timeout"`
	ReflectionRetries int    `yaml:"reflection_retries"`
	PromptMaxItems    int    `yaml:"prompt_max_items"`
	PromptMaxBytes    int    `yaml:"prompt_max_bytes"`
	// ConsolidationAutomatic and ConsolidationThreshold are reserved for
	// future automatic consolidation scheduling. They are validated but
	// currently no-ops; consolidation is launched manually.
	ConsolidationAutomatic bool                    `yaml:"consolidation_automatic"`
	ConsolidationThreshold int                     `yaml:"consolidation_threshold"`
	Embedding              LearningEmbeddingConfig `yaml:"embedding"`
}

type LearningEmbeddingConfig struct {
	Enabled    bool   `yaml:"enabled"`
	Provider   string `yaml:"provider"`
	Model      string `yaml:"model"`
	BaseURL    string `yaml:"base_url"`
	APIKeyEnv  string `yaml:"api_key_env"`
	Timeout    string `yaml:"timeout"`
	Dimensions int    `yaml:"dimensions"`
	BatchSize  int    `yaml:"batch_size"`
}

// WorkflowsConfig holds workflow launch conveniences.
type WorkflowsConfig struct {
	Repositories []WorkflowRepositoryConfig `yaml:"repositories"`
}

// RepositoryConfig is a shared repository/path preset used by workflows,
// task context discovery, and agent launch surfaces.
type RepositoryConfig struct {
	Name         string   `yaml:"name" json:"name"`
	Repo         string   `yaml:"repo" json:"repo"`
	PrimaryDir   string   `yaml:"primary_dir" json:"primary_dir"`
	BaseBranch   string   `yaml:"base_branch" json:"base_branch,omitempty"`
	JiraProjects []string `yaml:"jira_projects" json:"jira_projects,omitempty"`
	Workspaces   []string `yaml:"workspaces" json:"workspaces,omitempty"`
}

// WorkflowRepositoryConfig is retained only to load legacy configuration.
type WorkflowRepositoryConfig = RepositoryConfig

// GroupsConfig holds task grouping defaults.
type GroupsConfig struct {
	Defaults []string `yaml:"defaults"`
}

// WorktreesConfig holds optional integrations for creating task worktrees.
type WorktreesConfig struct {
	Yggdrasil YggdrasilConfig `yaml:"yggdrasil"`
}

// YggdrasilConfig controls the optional Yggdrasil worktree integration.
type YggdrasilConfig struct {
	Enabled bool `yaml:"enabled"`
}

// AdapterConfig holds per-adapter launch settings (e.g. extra CLI flags
// passed to `claude`, `chimera`, or `codex` when a swarm participant is auto-launched).
type AdapterConfig struct {
	// LaunchArgs are appended to the adapter's auto-launch command, after
	// the role-prompt flag. Use this to enable adapter-specific modes (e.g.
	// `["--sandbox"]` for chimera).
	LaunchArgs []string `yaml:"launch_args"`
	// Modes maps swarm role labels to adapter-specific mode names that the
	// adapter activates at launch. The key is the role label
	// ("conductor" or any free-form worker role like "backend"); the value
	// is the adapter's mode name. Adapters that don't have a "mode"
	// concept ignore this field.
	//
	// Resolution: exact role match wins; otherwise non-conductor roles fall
	// back to the "worker" key. When the entire field is unset, adapters
	// use their built-in defaults (e.g. `legato-orchestrator` /
	// `legato-worker` for Chimera). To disable mode injection entirely,
	// set the field to an empty map (`modes: {}`).
	Modes map[string]string `yaml:"modes"`
	// Tiers defines named launch profiles per adapter (e.g. small/medium/large
	// or haiku/sonnet/opus). The conductor picks a tier per sub-task in its
	// plan, and the agent service appends the tier's launch_args after the
	// adapter's base launch_args when spawning the worker. Tier args layered
	// last so a tier-specified flag (typically `--model`) wins on conflicts.
	Tiers map[string]TierConfig `yaml:"tiers"`
	// NativeBridge controls whether sessions of this adapter are connected to
	// Legato beyond their terminal, which lets Legato message, interrupt and
	// approve directly and show the session in the native panel. `claude-code`
	// sessions load the Legato mod; `codex` sessions are started through
	// `legato agent codex`, sharing a Codex app server with Legato's bridge.
	// Chimera loads Legato's v1 mod; false keeps its legacy discovery/hooks.
	// Unset means enabled; false keeps Claude Code and Codex tmux-only.
	// Other adapters ignore it.
	NativeBridge *bool `yaml:"native_bridge"`
	// Models are the model IDs the native panel offers for sessions of this
	// adapter, beside the model each session already runs. Only `claude-code`
	// reads it, and it takes full IDs (`claude-sonnet-5-5`), not the aliases
	// `/model` accepts: a choice is applied to each request as it is sent,
	// where the engine no longer resolves aliases.
	Models []string `yaml:"models"`
	// Command is the tool's executable, for a tool installed off PATH. Only
	// `antigravity` reads it: unset, agy on PATH, else ~/.local/bin/agy.
	Command string `yaml:"command"`
	// FlattenNamespaceTools names the Codex model providers whose MCP tools
	// must be sent as plain functions: providers that take the Responses API
	// but drop its namespace tool type (LM Studio, llama.cpp). Only `codex`
	// reads it. Each entry maps the provider id, as the operator's
	// ~/.codex/config.toml defines it (with wire_api = "responses"), to the
	// upstream base URL a session's adapter forwards to. Legato overrides
	// only that provider's base_url for the session; nothing is written to
	// the operator's file.
	FlattenNamespaceTools map[string]string `yaml:"flatten_namespace_tools"`
}

// codexProviderIDPattern is what a Codex model provider id may be here: a
// segment of the TOML dotted key in the -c override Legato writes, and a path
// segment of the adapter's address.
var codexProviderIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// validateCodexFlattenedProviders checks the codex adapter's provider map:
// ids that would break the override, and upstreams that are not absolute
// http or https addresses.
func validateCodexFlattenedProviders(cfg *Config) error {
	configured, ok := cfg.Adapters["codex"]
	if !ok {
		return nil
	}
	for id, upstream := range configured.FlattenNamespaceTools {
		if !codexProviderIDPattern.MatchString(id) {
			return fmt.Errorf("adapters.codex.flatten_namespace_tools: provider id %q may hold only letters, digits, _ and -", id)
		}
		parsed, err := url.Parse(upstream)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return fmt.Errorf("adapters.codex.flatten_namespace_tools.%s: %q is not an absolute http or https address", id, upstream)
		}
	}
	return nil
}

// TierConfig describes a single named launch profile for an adapter — see
// docs/ai/swarm.md § Tiers for the full ordering and validation rules.
type TierConfig struct {
	// Description is the one-liner the conductor sees when picking a tier.
	Description string `yaml:"description"`
	// LaunchArgs are appended after the adapter's base LaunchArgs.
	LaunchArgs []string `yaml:"launch_args"`
}

// SwarmParticipantConfig selects the adapter and model for a swarm role.
type SwarmParticipantConfig struct {
	Agent   string `yaml:"agent"`
	Account string `yaml:"account"`
	Model   string `yaml:"model"`
}

// SwarmConfig holds swarm-orchestration settings.
type SwarmConfig struct {
	// Enabled turns the swarm features on: the conductor and worker agents,
	// the `legato swarm` commands, the /api/swarm endpoints and the swarm
	// controls of the TUI and the web UI. Off by default.
	Enabled bool `yaml:"enabled"`
	// MaxConcurrentAgents caps the number of live workers per swarm.
	// Zero or negative falls back to 4 at runtime.
	MaxConcurrentAgents int `yaml:"max_concurrent_agents"`
	// MaxSubtasksPerPlan caps the size of a single plan submission.
	// Zero or negative falls back to 10 at runtime.
	MaxSubtasksPerPlan int `yaml:"max_subtasks_per_plan"`
	// MaxStepsPerPlan caps the number of steps in a single plan.
	// Zero or negative falls back to 10 at runtime.
	MaxStepsPerPlan int `yaml:"max_steps_per_plan"`
	// Conductor selects the adapter and model for newly spawned conductors.
	// An empty agent falls back to Worker.Agent, then the registered default.
	Conductor SwarmParticipantConfig `yaml:"conductor"`
	// Worker selects the adapter and model for workers without plan overrides.
	Worker SwarmParticipantConfig `yaml:"worker"`
	// StrictScope makes scope-overlap conflicts hard-block dispatch instead
	// of advisory.
	StrictScope bool `yaml:"strict_scope"`
	// BriefKickoffDelayMs is the delay (in ms) between auto-launch and the
	// "read your brief" send-keys kickoff. Tune up if your AI tool boots
	// slowly enough that the kickoff lands during boot. Default 250ms.
	BriefKickoffDelayMs int `yaml:"brief_kickoff_delay_ms"`
	// Prompts allows overriding role system prompts per adapter.
	// Outer key: free-form role label ("conductor", "backend", etc.).
	// Inner key: adapter name ("claude-code", "chimera", "codex").
	Prompts map[string]map[string]string `yaml:"prompts"`
}

type TLSConfig struct {
	Enabled  bool   `yaml:"enabled"`  // enable auto-generated HTTPS; explicit cert/key also enable TLS
	Cert     string `yaml:"cert"`     // path to TLS certificate PEM file
	Key      string `yaml:"key"`      // path to TLS private key PEM file
	Hostname string `yaml:"hostname"` // additional DNS name for auto-generated certs (e.g. "mybox.local")
}

// NtfyConfig holds ntfy.sh push notification settings.
type NtfyConfig struct {
	URL   string `yaml:"url"`   // ntfy server URL, e.g. https://ntfy.sh
	Topic string `yaml:"topic"` // topic name to publish to
	Token string `yaml:"token"` // optional access token for private topics
}

// NotificationsConfig holds notification settings.
type NotificationsConfig struct {
	Ntfy NtfyConfig            `yaml:"ntfy"`
	OS   OSNotificationsConfig `yaml:"os"`
	// Approvals sends an ntfy notification for each new approval request.
	// Default true.
	Approvals *bool `yaml:"approvals"`
	// Handoff sends an ntfy notification for an away task that failed or
	// was lost on its worker, and a worker that no longer accepts this
	// main or has been unreachable for 15 minutes. Default true.
	Handoff *bool `yaml:"handoff"`
	// Usage notifies on usage profile switches. Default true.
	Usage *bool `yaml:"usage" json:"usage"`
}

// ApprovalsEnabled reports whether new approvals send a notification.
func (n NotificationsConfig) ApprovalsEnabled() bool {
	return n.Approvals == nil || *n.Approvals
}

// HandoffEnabled reports whether a main notifies the phone about its away
// tasks and workers.
func (n NotificationsConfig) HandoffEnabled() bool {
	return n.Handoff == nil || *n.Handoff
}

// UsageEnabled reports whether usage profile switches send a notification.
func (n NotificationsConfig) UsageEnabled() bool {
	return n.Usage == nil || *n.Usage
}

// OSNotificationsConfig holds OS-native desktop notification settings.
type OSNotificationsConfig struct {
	Enabled bool `yaml:"enabled"` // enable OS desktop notifications (Linux/macOS)
}

type WebConfig struct {
	Enabled bool      `yaml:"enabled"` // auto-start web server alongside TUI
	Port    string    `yaml:"port"`    // default "3080"
	TLS     TLSConfig `yaml:"tls"`
	// Discovery announces the web server on the local network (mDNS) so the
	// Legato app can find it. Default true.
	Discovery *bool `yaml:"discovery"`
	// PublicURL is the address a phone uses for this server, in the links of
	// approval notifications. Optional: without it Legato uses the first
	// local network address it announces.
	PublicURL string `yaml:"public_url"`
	// Tint is a colour that tells this Legato from others in the web UI:
	// one of service.Tints, or none.
	Tint string `yaml:"tint"`
	// Rail says which kinds of Attention item the Attention rail shows.
	Rail RailConfig `yaml:"rail"`
}

// RailConfig switches each group of Attention items in the Attention rail,
// which shows only items that need the operator or alert them. Unset, every
// group is shown. The Attention page always lists everything.
type RailConfig struct {
	// What agents post for the operator (for_operator), by kind: what they
	// ask to do, and questions. Finished work and the rest is FYI.
	Actions   *bool `yaml:"actions"`
	Questions *bool `yaml:"questions"`
	// Approvals: requests that hold an agent mid-turn, and paired
	// instances' change sets.
	Approvals *bool `yaml:"approvals"`
	// Agents waiting for the operator.
	Agents *bool `yaml:"agents"`
	// Workflows: gates, paused steps, briefs, stuck review loops, triggers.
	Workflows *bool `yaml:"workflows"`
	Plans     *bool `yaml:"plans"`
	// Review: review tours ready, handoffs done.
	Review *bool `yaml:"review"`
	// Merge: pull requests that wait on the operator, Argus's cases.
	Merge *bool `yaml:"merge"`
	// Legato: security incidents, devices reset, a restart rolled back,
	// handoffs and workers, and any kind with no group of its own.
	Legato *bool `yaml:"legato"`
	// Snooze is how long the phone's Attention sheet stays closed after the
	// operator closes it, before it opens by itself again (a Go duration;
	// unset, DefaultRailSnooze). A new item that holds work ends it sooner.
	Snooze string `yaml:"snooze"`
}

// DefaultRailSnooze is how long a closed Attention sheet stays away when
// web.rail.snooze is unset.
const DefaultRailSnooze = 30 * time.Minute

// SnoozeDuration is the snooze as a duration: DefaultRailSnooze when unset
// or not a positive duration.
func (r RailConfig) SnoozeDuration() time.Duration {
	if d, err := time.ParseDuration(r.Snooze); err == nil && d > 0 {
		return d
	}
	return DefaultRailSnooze
}

// RailGroups are the rail's groups, in the order Settings lists them.
var RailGroups = []string{"actions", "questions", "approvals", "agents", "workflows", "plans", "review", "merge", "legato"}

// Shows says whether the rail shows a group.
func (r RailConfig) Shows(group string) bool {
	var set *bool
	switch group {
	case "actions":
		set = r.Actions
	case "questions":
		set = r.Questions
	case "approvals":
		set = r.Approvals
	case "agents":
		set = r.Agents
	case "workflows":
		set = r.Workflows
	case "plans":
		set = r.Plans
	case "review":
		set = r.Review
	case "merge":
		set = r.Merge
	case "legato":
		set = r.Legato
	default:
		return false
	}
	return set == nil || *set
}

type GitHubConfig struct {
	Auth                        string `yaml:"auth"`
	Token                       string `yaml:"token"`
	PollIntervalSeconds         int    `yaml:"poll_interval_seconds"`          // unresolved PRs (branch-only, no PR yet) — default 600s (10 min)
	ResolvedPollIntervalSeconds int    `yaml:"resolved_poll_interval_seconds"` // resolved PRs (have PR number) — default 600s (10 min)
	// AppLogins are the bot logins of Legato's own GitHub Apps (such as
	// my-legato-reviewer[bot]): their reviews never fire a pull request
	// trigger. Legato also learns them from the reviews it posts.
	AppLogins []string `yaml:"app_logins"`
}

type WorkspaceConfig struct {
	Name  string `yaml:"name"`
	Color string `yaml:"color"`
	// Path is the filesystem location associated with this workspace.
	// When set, the swarm-init overlay pre-fills the working directory from
	// the selected card's workspace path.
	Path string `yaml:"path,omitempty"`
}

type AgentsConfig struct {
	// DefaultTool is the agent tool a spawn that names none starts:
	// claude-code, codex or chimera. Empty falls back to swarm.worker.agent,
	// then claude-code; see Config.DefaultAgentTool.
	DefaultTool     string            `yaml:"default_tool"`
	EscapeKey       string            `yaml:"escape_key"`
	TmuxOptions     map[string]string `yaml:"tmux_options"`
	SparklineWindow string            `yaml:"sparkline_window"` // Go duration string, default "10m"
	PeerAwareness   bool              `yaml:"peer_awareness"`   // automatic peer context and join notices; default true
	// Reviews tells agents to capture review tours and handoff packets at
	// the end of their work. Default true; false tells them to skip both
	// unless the person asks.
	Reviews bool `yaml:"reviews"`
	// Guidance is text for the launch prompt of agents working in a
	// repository; see AgentGuidance.
	Guidance []AgentGuidance `yaml:"guidance"`
	// RepositoryResources gives named resources to every agent working in
	// a repository; see RepositoryResources.
	RepositoryResources []RepositoryResources `yaml:"repository_resources"`
	// CloneHooks are the operator's scripts that ready a repository's job
	// clones on the host; see CloneHook. None by default.
	CloneHooks []CloneHook        `yaml:"clone_hooks"`
	MCP        AgentMCPConfig     `yaml:"mcp"`
	Sandbox    AgentSandboxConfig `yaml:"sandbox"`
	History    AgentHistoryConfig `yaml:"history"`
	Compact    AgentCompactConfig `yaml:"compact"`
}

// AgentCompactConfig configures compaction that Legato starts on its own.
type AgentCompactConfig struct {
	// AutoPercent compacts an idle native agent whose context window is at
	// least this full, in percent; 0, the default, never does. Each tool
	// still compacts itself near its own limit.
	AutoPercent int `yaml:"auto_percent"`
}

// AgentHistoryConfig configures the session history: the conversations
// Legato's agents had, which it keeps to restore them.
type AgentHistoryConfig struct {
	// Keep is how long an entry is kept after it was last used: a Go
	// duration or a number of days (180d), 180d when unset, 0 to keep
	// entries until they are forgotten.
	Keep string `yaml:"keep"`
}

// DefaultAgentHistoryKeep is Keep when unset.
const DefaultAgentHistoryKeep = 180 * 24 * time.Hour

// KeepDuration is Keep as a duration; forever when it is 0.
func (c AgentHistoryConfig) KeepDuration() (d time.Duration, forever bool) {
	if strings.TrimSpace(c.Keep) == "" {
		return DefaultAgentHistoryKeep, false
	}
	d, err := parseKeepIdle(c.Keep)
	if err != nil {
		return DefaultAgentHistoryKeep, false
	}
	return d, d == 0
}

// checkAgentHistoryKeep is agents.history.keep's rule.
func checkAgentHistoryKeep(v any) error {
	value, _ := v.(string)
	if strings.TrimSpace(value) == "" {
		return nil
	}
	if _, err := parseKeepIdle(value); err != nil {
		return fmt.Errorf("agents.history.keep must be a duration such as 180d or 36h, or 0 to keep entries until forgotten: %w", err)
	}
	return nil
}

// AgentMCPConfig configures the tools Legato gives the agents it launches,
// through the MCP server `legato mcp serve`.
type AgentMCPConfig struct {
	// Enabled adds the server to every agent session Legato launches.
	// Default true.
	Enabled bool `yaml:"enabled"`
	// ResourceDomains are the hosts HTML an agent shows may load scripts,
	// styles, fonts and images from. An empty list allows none.
	ResourceDomains []string `yaml:"resource_domains"`
}

// DefaultAgentResourceDomains are the hosts an agent's HTML may load from
// unless the config says otherwise: the common script and font CDNs.
func DefaultAgentResourceDomains() []string {
	return []string{"cdnjs.cloudflare.com", "cdn.jsdelivr.net", "unpkg.com", "fonts.googleapis.com", "fonts.gstatic.com"}
}

type JiraConfig struct {
	BaseURL                string   `yaml:"base_url"`
	Email                  string   `yaml:"email"`
	APIToken               string   `yaml:"api_token"`
	ProjectKeys            []string `yaml:"project_keys"`
	JQLFilter              string   `yaml:"jql_filter"`
	SyncIntervalSeconds    int      `yaml:"sync_interval_seconds"`
	StatusSyncEnabled      bool     `yaml:"status_sync_enabled"`
	AttachmentMaxSizeBytes int64    `yaml:"attachment_max_size_bytes"`
}

// BurnliteConfig is Burnlite as a ticket provider. Legato reads it only once
// it is connected (legato integration connect burnlite, or Settings in the
// web UI); url is the address to connect to.
type BurnliteConfig struct {
	URL string `yaml:"url"`
	// Projects are the project keys searched for import; none is every one.
	Projects            []string `yaml:"projects"`
	SyncIntervalSeconds int      `yaml:"sync_interval_seconds"`
	// StatusSyncEnabled moves a card when its task changes state in Burnlite.
	StatusSyncEnabled bool            `yaml:"status_sync_enabled"`
	Columns           BurnliteColumns `yaml:"columns"`
}

// BurnliteColumns are the board columns of a Burnlite task's states.
type BurnliteColumns struct {
	// Ready: open, not claimed, no open Blocker (Burnlite's frontier).
	Ready   string `yaml:"ready"`
	Blocked string `yaml:"blocked"`
	Claimed string `yaml:"claimed"`
	Closed  string `yaml:"closed"`
}

type BoardConfig struct {
	Columns []ColumnConfig `yaml:"columns"`
}

type ColumnConfig struct {
	Name               string   `yaml:"name"`
	RemoteStatuses     []string `yaml:"remote_statuses"`
	RemoteTransitionID string   `yaml:"remote_transition_id"`
}

// VoiceConfig holds optional voice-to-tmux dictation settings. When Enabled
// is false (the default), the voice feature is entirely hidden from the TUI.
type VoiceConfig struct {
	// Enabled gates the voice feature. When false the 'v' keybinding is
	// hidden and the voice service is not constructed.
	Enabled bool `yaml:"enabled"`
	// WhisperURL is the full URL of the faster-whisper (OpenAI-compatible)
	// transcription endpoint, e.g. "http://192.168.1.50:8000/v1/audio/transcriptions".
	WhisperURL string `yaml:"whisper_url"`
	// AutoSend sends the Enter key after the transcribed text so the agent
	// immediately processes the message. When false the text is typed into
	// the pane but not submitted.
	AutoSend bool `yaml:"autosend"`
	// MicDevice is the ALSA device name for audio capture (e.g. "hw:1,0"
	// or "default"). Empty falls back to "default" at runtime.
	MicDevice string `yaml:"mic_device"`
	// Backend is what transcribes: wyoming (the server at WhisperURL) or
	// local (a runtime and model Legato downloads and runs itself). Empty
	// is wyoming, so a configuration from before local stays as it was.
	Backend string `yaml:"backend"`
	// Language is what is spoken, as an ISO 639-1 code; auto lets the
	// model tell. Empty is en.
	Language string `yaml:"language"`
	// Local is the local backend's runtime and model.
	Local VoiceLocalConfig `yaml:"local"`
}

// The transcription backends.
const (
	VoiceBackendWyoming = "wyoming"
	VoiceBackendLocal   = "local"
)

// VoiceLocalConfig is the runtime and model the local backend runs.
type VoiceLocalConfig struct {
	// Model is transcribe-2 or transcribe-2-nano; empty chooses by the
	// accelerator: the 2B model on a GPU, Nano on a CPU.
	Model string `yaml:"model"`
	// Quant is the model's quantisation; empty is q8_0.
	Quant string `yaml:"quant"`
	// Accelerator is auto, cpu, vulkan, cuda, hip or metal; empty is auto,
	// which takes a GPU when one is usable.
	Accelerator string `yaml:"accelerator"`
}

// BackendName is the backend in use: local when asked for, else wyoming.
func (v VoiceConfig) BackendName() string {
	if strings.TrimSpace(v.Backend) == VoiceBackendLocal {
		return VoiceBackendLocal
	}
	return VoiceBackendWyoming
}

// LanguageCode is the language spoken: en when unset.
func (v VoiceConfig) LanguageCode() string {
	if l := strings.TrimSpace(v.Language); l != "" {
		return l
	}
	return "en"
}

// Transcribes reports whether this configuration gives Legato
// transcription: voice on, and a Wyoming address or the local backend.
func (v VoiceConfig) Transcribes() bool {
	if !v.Enabled {
		return false
	}
	return v.BackendName() == VoiceBackendLocal || strings.TrimSpace(v.WhisperURL) != ""
}

type KeybindingsConfig struct {
	VimMode bool `yaml:"vim_mode"`
}

type DBConfig struct {
	Driver string `yaml:"driver"`
	Path   string `yaml:"path"`
}

type ResolvedDatabase struct {
	Driver string
	Path   string
}

// ResolveConfigPath returns the config file path using precedence:
// 1. $LEGATO_CONFIG  2. $XDG_CONFIG_HOME/legato/config.yaml  3. ~/.config/legato/config.yaml
func ResolveConfigPath() string {
	if p := os.Getenv("LEGATO_CONFIG"); p != "" {
		return p
	}
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "legato", "config.yaml")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "legato", "config.yaml")
}

// Load reads and parses the config file, expanding env vars and applying defaults.
// Returns a default config without error if the file does not exist.
func Load() (*Config, error) {
	data, err := os.ReadFile(ResolveConfigPath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			// No file is an empty one: the same defaults, and nothing
			// pinned.
			return LoadBytes(nil)
		}
		return nil, err
	}
	return LoadBytes(data)
}

// LoadBytes reads a config.yaml from data, as Load reads the file: for a
// check of an edited copy before it is written.
func LoadBytes(data []byte) (*Config, error) {
	cfg := defaults()

	// Capture macros from the raw file before os.ExpandEnv touches $VARs.
	// Macros are sent verbatim to agent tmux panes, so env vars inside
	// macro keys must stay literal.
	rawMacros, err := extractMacrosRaw(data)
	if err != nil {
		return nil, fmt.Errorf("parsing raw macros: %w", err)
	}

	// Clone hooks are shell scripts: their $VARs are the shell's, set when
	// the hook runs, never Legato's at load.
	rawCloneHooks, err := extractCloneHooksRaw(data)
	if err != nil {
		return nil, fmt.Errorf("parsing raw clone hooks: %w", err)
	}

	expanded := os.ExpandEnv(string(data))

	if err := validateRemovedSwarmKeys([]byte(expanded)); err != nil {
		return nil, err
	}
	if err := yaml.Unmarshal([]byte(expanded), cfg); err != nil {
		return nil, err
	}

	cfg.Macros = rawMacros
	cfg.Agents.CloneHooks = rawCloneHooks
	// Before auto was a level, risky's auto meant the default: a file
	// written then keeps that meaning. Risky auto is chosen in Settings.
	if strings.TrimSpace(cfg.Reeve.Levels.Risky) == "auto" {
		cfg.Reeve.Levels.Risky = "default"
	}
	if len(cfg.Repositories) == 0 && len(cfg.Workflows.Repositories) > 0 {
		cfg.Repositories = append([]RepositoryConfig(nil), cfg.Workflows.Repositories...)
	}

	applyDefaults(cfg)
	if err := validate(cfg); err != nil {
		return nil, err
	}
	cfg.pins = pinnedKeys([]byte(expanded))
	cfg.lines = fileLines([]byte(expanded))
	recordFileEntries(cfg)
	return cfg, nil
}

// validate checks a configuration and normalizes it, with the rules Load
// uses for a file: Overlay runs it again on the effective configuration.
func validate(cfg *Config) error {
	if err := validateVoice(cfg.Voice); err != nil {
		return err
	}
	if cfg.GitHub.Auth != "auto" && cfg.GitHub.Auth != "gh" && cfg.GitHub.Auth != "token" {
		return fmt.Errorf("github.auth must be auto, gh, or token")
	}
	if err := ValidateSwarmConfig(cfg); err != nil {
		return err
	}
	if err := CheckReeveName(cfg.Reeve.Name); err != nil {
		return fmt.Errorf("reeve.name: %w", err)
	}
	if err := ValidateRepositoryCache(cfg); err != nil {
		return err
	}
	if err := checkAgentHistoryKeep(cfg.Agents.History.Keep); err != nil {
		return err
	}
	if err := checkUsage(cfg.Usage); err != nil {
		return err
	}
	if err := ValidateUsageProfiles(cfg); err != nil {
		return err
	}
	if err := ValidateLearningConfig(cfg); err != nil {
		return err
	}
	if err := ValidateKnowledgeConfig(cfg); err != nil {
		return err
	}
	if err := ValidateWorkspaceDefaults(cfg); err != nil {
		return err
	}
	if err := normalizeManticoreConfig(cfg); err != nil {
		return err
	}
	cfg.Engram.Command = strings.TrimSpace(cfg.Engram.Command)
	switch cfg.Engram.Enabled {
	case EngramAuto, EngramOn, EngramOff:
	default:
		return fmt.Errorf("engram.enabled must be auto, on or off, got %q", cfg.Engram.Enabled)
	}
	if err := normalizeIntegrations(cfg); err != nil {
		return err
	}
	if err := normalizePullRequests(cfg); err != nil {
		return err
	}
	if err := normalizeAgentMCPConfig(cfg); err != nil {
		return err
	}
	if err := normalizeAgentGuidance(cfg); err != nil {
		return err
	}
	if err := normalizeCloneHooks(cfg); err != nil {
		return err
	}
	if err := normalizeResources(cfg); err != nil {
		return err
	}
	if err := normalizeRepositoryResources(cfg); err != nil {
		return err
	}
	if err := normalizeFolders(cfg); err != nil {
		return err
	}
	if err := normalizeAgentSandbox(cfg); err != nil {
		return err
	}
	if err := normalizeCredentials(cfg); err != nil {
		return err
	}
	if err := ValidateReviewPasses(cfg); err != nil {
		return err
	}
	if err := validateEvals(cfg); err != nil {
		return err
	}
	for _, m := range cfg.Macros {
		if err := m.Validate(); err != nil {
			return err
		}
	}
	if addr := cfg.Designs.ContentAddr; addr != "" {
		if _, port, err := net.SplitHostPort(addr); err != nil || port == "" {
			return fmt.Errorf("designs.content_addr %q: want host:port or :port", addr)
		}
	}
	if cfg.Web.PublicURL != "" {
		if u, err := url.Parse(cfg.Web.PublicURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("web.public_url %q: want an http or https address", cfg.Web.PublicURL)
		}
	}
	if err := validateCodexFlattenedProviders(cfg); err != nil {
		return err
	}
	return nil
}

var resourceDomainPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

// normalizeAgentMCPConfig lower-cases and de-duplicates the hosts an agent's
// HTML may load from, and rejects anything that is not a plain host name.
// The list becomes part of a content security policy in the browser, so a
// scheme, a wildcard or a policy keyword must never get through.
func normalizeAgentMCPConfig(cfg *Config) error {
	domains := make([]string, 0, len(cfg.Agents.MCP.ResourceDomains))
	seen := map[string]bool{}
	for _, entry := range cfg.Agents.MCP.ResourceDomains {
		domain := strings.ToLower(strings.TrimSpace(entry))
		if !resourceDomainPattern.MatchString(domain) {
			return fmt.Errorf("agents.mcp.resource_domains: %q is not a host name such as cdn.jsdelivr.net", entry)
		}
		if !seen[domain] {
			seen[domain] = true
			domains = append(domains, domain)
		}
	}
	cfg.Agents.MCP.ResourceDomains = domains
	return nil
}

// normalizeManticoreConfig trims the Manticore settings and rejects an
// instance that is only half described: reporting needs both where to send
// and the key that says whose usage it is.
func normalizeManticoreConfig(cfg *Config) error {
	manticore := &cfg.Manticore
	manticore.URL = strings.TrimRight(strings.TrimSpace(manticore.URL), "/")
	manticore.APIKey = strings.TrimSpace(manticore.APIKey)
	if manticore.URL == "" && manticore.APIKey == "" {
		return nil
	}
	if manticore.URL == "" {
		return fmt.Errorf("manticore.url is required when manticore.api_key is set")
	}
	parsed, err := url.Parse(manticore.URL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("manticore.url must be an http or https address, got %q", manticore.URL)
	}
	if manticore.APIKey == "" {
		return fmt.Errorf("manticore.api_key is required when manticore.url is set")
	}
	return nil
}

// ValidateWorkspaceDefaults checks workspace identities and configured default references.
func ValidateWorkspaceDefaults(cfg *Config) error {
	workspaceNames := make(map[string]string, len(cfg.Workspaces))
	for _, workspace := range cfg.Workspaces {
		name := strings.TrimSpace(workspace.Name)
		if name == "" {
			return fmt.Errorf("workspace name must not be blank")
		}
		key := strings.ToLower(name)
		if _, exists := workspaceNames[key]; exists {
			return fmt.Errorf("duplicate workspace name %q", workspace.Name)
		}
		workspaceNames[key] = name
	}

	for key, name := range map[string]string{
		"default_workspace":        cfg.DefaultWorkspace,
		"default_import_workspace": cfg.DefaultImportWorkspace,
	} {
		if name == "" {
			continue
		}
		if _, exists := workspaceNames[strings.ToLower(strings.TrimSpace(name))]; !exists {
			return fmt.Errorf("%s %q does not match a configured workspace", key, name)
		}
	}
	return nil
}

// extractMacrosRaw unmarshals only the macros field from raw YAML bytes,
// skipping any env-var expansion so $VAR references stay literal.
func extractMacrosRaw(data []byte) ([]Macro, error) {
	var raw struct {
		Macros []Macro `yaml:"macros"`
	}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	return raw.Macros, nil
}

var supportedSwarmAgents = map[string]struct{}{
	"claude-code": {},
	"chimera":     {},
	"codex":       {},
	"antigravity": {},
}

func validateRemovedSwarmKeys(data []byte) error {
	var raw struct {
		Swarm map[string]yaml.Node `yaml:"swarm"`
	}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return err
	}
	replacements := map[string]string{
		"default_agent":   "swarm.worker.agent",
		"conductor_agent": "swarm.conductor.agent",
		"conductor_tier":  "swarm.conductor.model",
	}
	for _, key := range []string{"default_agent", "conductor_agent", "conductor_tier"} {
		if _, ok := raw.Swarm[key]; ok {
			return fmt.Errorf("swarm.%s was removed; use %s instead", key, replacements[key])
		}
	}
	return nil
}

// ValidateSwarmConfig validates the nested conductor and worker profiles.
func ValidateSwarmConfig(cfg *Config) error {
	if cfg == nil {
		return nil
	}
	profiles := []struct {
		name    string
		profile SwarmParticipantConfig
	}{
		{"conductor", cfg.Swarm.Conductor},
		{"worker", cfg.Swarm.Worker},
	}
	for _, item := range profiles {
		if item.profile.Agent != "" && strings.TrimSpace(item.profile.Agent) == "" {
			return fmt.Errorf("swarm.%s.agent must not be blank", item.name)
		}
		if item.profile.Model != "" && strings.TrimSpace(item.profile.Model) == "" {
			return fmt.Errorf("swarm.%s.model must not be blank", item.name)
		}
		if item.profile.Agent != "" {
			if _, ok := supportedSwarmAgents[item.profile.Agent]; !ok {
				return fmt.Errorf("swarm.%s.agent %q is not a registered adapter", item.name, item.profile.Agent)
			}
		}
	}
	return nil
}

// ValidateLearningConfig validates bounded learning settings and, when enabled,
// verifies trigger columns and curator references against the loaded config.
func ValidateLearningConfig(cfg *Config) error {
	if cfg == nil {
		return nil
	}
	learning := cfg.Learning
	positive := []struct {
		name  string
		value int
	}{
		{"learning.packet_max_items", learning.PacketMaxItems},
		{"learning.packet_max_bytes", learning.PacketMaxBytes},
		{"learning.reflection_retries", learning.ReflectionRetries},
		{"learning.prompt_max_items", learning.PromptMaxItems},
		{"learning.prompt_max_bytes", learning.PromptMaxBytes},
		{"learning.consolidation_threshold", learning.ConsolidationThreshold},
	}
	for _, limit := range positive {
		if limit.value <= 0 {
			return fmt.Errorf("%s must be positive", limit.name)
		}
	}
	timeout, err := time.ParseDuration(learning.ReflectionTimeout)
	if err != nil || timeout <= 0 {
		return fmt.Errorf("learning.reflection_timeout must be a positive duration")
	}

	if learning.Embedding.Enabled {
		if learning.Embedding.Provider != "openai-compatible" {
			return fmt.Errorf("learning.embedding.provider must be openai-compatible")
		}
		if strings.TrimSpace(learning.Embedding.Model) == "" || strings.TrimSpace(learning.Embedding.BaseURL) == "" {
			return fmt.Errorf("learning.embedding.model and base_url are required when embeddings are enabled")
		}
		if timeout, err := time.ParseDuration(learning.Embedding.Timeout); err != nil || timeout <= 0 {
			return fmt.Errorf("learning.embedding.timeout must be a positive duration")
		}
		if learning.Embedding.Dimensions < 0 || learning.Embedding.BatchSize <= 0 {
			return fmt.Errorf("learning.embedding.dimensions must not be negative and batch_size must be positive")
		}
	}

	if learning.CuratorWorkingDir != "" && !filepath.IsAbs(learning.CuratorWorkingDir) {
		return fmt.Errorf("learning.curator_working_dir must be an absolute path")
	}
	// learning.enabled and learning.transition_columns are deprecated:
	// automatic Learn is the learn workflow, and Legato read them once to
	// install it (cmd/legato/learning_migration.go). What they say never
	// stops a start. The curator settings are checked when a manual
	// legato learn command builds its workflow.
	return nil
}

// ResolveEditor returns the editor command using precedence:
// 1. cfg.Editor  2. $VISUAL  3. $EDITOR  4. vi
func ResolveEditor(cfg *Config) string {
	if cfg.Editor != "" {
		return cfg.Editor
	}
	if v := os.Getenv("VISUAL"); v != "" {
		return v
	}
	if e := os.Getenv("EDITOR"); e != "" {
		return e
	}
	return "vi"
}

// ResolveDBPath returns the database file path using precedence:
// 1. cfg.DB.Path  2. $XDG_DATA_HOME/legato/legato.db  3. ~/.local/share/legato/legato.db
func ResolveDBPath(cfg *Config) string {
	if cfg.DB.Path != "" {
		return cfg.DB.Path
	}
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		return filepath.Join(xdg, "legato", "legato.db")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "share", "legato", "legato.db")
}

func ResolveDatabase(cfg *Config) (ResolvedDatabase, error) {
	driver := strings.ToLower(strings.TrimSpace(cfg.DB.Driver))
	if driver == "" {
		driver = "sqlite"
	}
	if driver != "sqlite" {
		return ResolvedDatabase{}, fmt.Errorf("database driver %q is not supported", driver)
	}
	return ResolvedDatabase{Driver: driver, Path: ResolveDBPath(cfg)}, nil
}

func ResolveDataDir(cfg *Config) string {
	if cfg.DataDir != "" {
		return cfg.DataDir
	}
	return filepath.Dir(ResolveDBPath(cfg))
}

var defaultBurnliteColumns = BurnliteColumns{Ready: "Ready", Blocked: "Backlog", Claimed: "Doing", Closed: "Done"}

func defaults() *Config {
	return &Config{
		Jira: JiraConfig{
			SyncIntervalSeconds:    60,
			StatusSyncEnabled:      true,
			AttachmentMaxSizeBytes: 25 * 1024 * 1024,
		},
		Burnlite: BurnliteConfig{
			SyncIntervalSeconds: 60,
			StatusSyncEnabled:   true,
			Columns:             defaultBurnliteColumns,
		},
		ReviewPasses: defaultReviewPasses(),
		Evals:        EvalsConfig{MaxConcurrent: DefaultEvalsMaxConcurrent},
		Integrations: IntegrationsConfig{MQTT: MQTTConfig{DiscoveryPrefix: "homeassistant"}},
		Board: BoardConfig{
			Columns: DefaultColumns(),
		},
		Theme: "default",
		Keybindings: KeybindingsConfig{
			VimMode: true,
		},
		Agents: AgentsConfig{PeerAwareness: true, Reviews: true, MCP: AgentMCPConfig{Enabled: true, ResourceDomains: DefaultAgentResourceDomains()}},
		Learning: LearningConfig{
			PacketMaxItems:         100,
			PacketMaxBytes:         256 * 1024,
			ReflectionTimeout:      "5m",
			ReflectionRetries:      3,
			PromptMaxItems:         20,
			PromptMaxBytes:         16 * 1024,
			ConsolidationThreshold: 50,
			Embedding:              LearningEmbeddingConfig{Provider: "openai-compatible", BaseURL: "https://api.openai.com/v1", APIKeyEnv: "OPENAI_API_KEY", Timeout: "30s", BatchSize: 32},
		},
	}
}

func applyDefaults(cfg *Config) {
	if cfg.GitHub.Auth == "" {
		cfg.GitHub.Auth = "auto"
	}
	if cfg.Jira.SyncIntervalSeconds == 0 {
		cfg.Jira.SyncIntervalSeconds = 60
	}
	if cfg.Jira.AttachmentMaxSizeBytes == 0 {
		cfg.Jira.AttachmentMaxSizeBytes = 25 * 1024 * 1024
	}
	if cfg.Burnlite.SyncIntervalSeconds == 0 {
		cfg.Burnlite.SyncIntervalSeconds = 60
	}
	for _, c := range []struct {
		value    *string
		fallback string
	}{
		{&cfg.Burnlite.Columns.Ready, defaultBurnliteColumns.Ready},
		{&cfg.Burnlite.Columns.Blocked, defaultBurnliteColumns.Blocked},
		{&cfg.Burnlite.Columns.Claimed, defaultBurnliteColumns.Claimed},
		{&cfg.Burnlite.Columns.Closed, defaultBurnliteColumns.Closed},
	} {
		if *c.value == "" {
			*c.value = c.fallback
		}
	}
	if cfg.Theme == "" {
		cfg.Theme = "default"
	}
	if cfg.Engram.Enabled == "" {
		cfg.Engram.Enabled = EngramAuto
	}
	if len(cfg.Board.Columns) == 0 {
		cfg.Board.Columns = DefaultColumns()
	}
	if cfg.Agents.EscapeKey == "" {
		cfg.Agents.EscapeKey = "ctrl+]"
	}
	if cfg.Agents.SparklineWindow == "" {
		cfg.Agents.SparklineWindow = "10m"
	}
	if cfg.GitHub.PollIntervalSeconds == 0 {
		cfg.GitHub.PollIntervalSeconds = 600
	}
	if cfg.GitHub.ResolvedPollIntervalSeconds == 0 {
		cfg.GitHub.ResolvedPollIntervalSeconds = 600
	}
	if cfg.Web.Port == "" {
		cfg.Web.Port = "3080"
	}
	if cfg.Notifications.Ntfy.URL == "" {
		cfg.Notifications.Ntfy.URL = "https://ntfy.sh"
	}
	applySSHAgent(cfg)
	cfg.Web.PublicURL = strings.TrimRight(strings.TrimSpace(cfg.Web.PublicURL), "/")
	// VimMode defaults to true — yaml unmarshals missing bool as false,
	// so we only set it if the entire keybindings section was absent.
	// Since yaml zero-value for bool is false, we handle this in defaults().
}

// applySSHAgent sets SSH_AUTH_SOCK in the process environment when an
// explicit override is configured, or when the env var is empty and a
// well-known agent socket (1Password) exists. This ensures spawned
// subprocesses (git, tmux sessions, workflow steps) can reach the SSH
// agent even when Legato's environment doesn't inherit it from the
// desktop session.
func applySSHAgent(cfg *Config) {
	if cfg.SSHAgentSocket != "" {
		os.Setenv("SSH_AUTH_SOCK", cfg.SSHAgentSocket)
		return
	}
	if os.Getenv("SSH_AUTH_SOCK") != "" {
		return
	}
	// Auto-detect 1Password's agent socket as a fallback
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	socket := filepath.Join(home, ".1password", "agent.sock")
	if info, err := os.Stat(socket); err == nil && !info.IsDir() {
		os.Setenv("SSH_AUTH_SOCK", socket)
	}
}

// DefaultColumns returns the default board columns.
func DefaultColumns() []ColumnConfig {
	return []ColumnConfig{
		{Name: "Backlog", RemoteStatuses: []string{"To Do", "Open", "Backlog"}},
		{Name: "Ready", RemoteStatuses: []string{"Ready for Dev", "Selected for Development"}},
		{Name: "Doing", RemoteStatuses: []string{"In Progress", "In Development"}},
		{Name: "Review", RemoteStatuses: []string{"In Review"}},
		{Name: "Done", RemoteStatuses: []string{"Done", "Closed"}},
	}
}

// RepositoryCacheConfig configures Legato's repository cache.
type RepositoryCacheConfig struct {
	// Enabled offers a fresh clone of a repository, on a branch of its
	// own, as a place to start an agent in the spawn dialog. Jobs and the
	// API can clone without it.
	Enabled bool `yaml:"enabled"`
	// MaxAge is how long a fetch of a cached repository is trusted before
	// a job that needs it fetches again: a Go duration, 5m when unset, 0
	// to fetch for every job.
	MaxAge string `yaml:"max_age"`
	// KeepIdle is how long a job clone no agent works in is kept, so the
	// next agent of a stack can work in it again: a Go duration or a number
	// of days (7d), 7d when unset, 0 to keep clones until they are removed
	// in Settings. One with unpushed commits is kept 7 days more.
	KeepIdle string `yaml:"keep_idle"`
}

// DefaultRepositoryCacheKeepIdle is KeepIdle when unset.
const DefaultRepositoryCacheKeepIdle = 7 * 24 * time.Hour

func parseKeepIdle(value string) (time.Duration, error) {
	value = strings.TrimSpace(value)
	if value == "0" {
		return 0, nil
	}
	if days, ok := strings.CutSuffix(value, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil || n < 0 {
			return 0, fmt.Errorf("%q is not a number of days", value)
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(value)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%q is not a duration", value)
	}
	return d, nil
}

// KeepIdleDuration is KeepIdle as a duration; forever when it is 0.
func (c RepositoryCacheConfig) KeepIdleDuration() (d time.Duration, forever bool) {
	if strings.TrimSpace(c.KeepIdle) == "" {
		return DefaultRepositoryCacheKeepIdle, false
	}
	d, err := parseKeepIdle(c.KeepIdle)
	if err != nil {
		return DefaultRepositoryCacheKeepIdle, false
	}
	return d, d == 0
}

// DefaultRepositoryCacheMaxAge is MaxAge when unset.
const DefaultRepositoryCacheMaxAge = 5 * time.Minute

// MaxAgeDuration is MaxAge as a duration.
func (c RepositoryCacheConfig) MaxAgeDuration() time.Duration {
	if strings.TrimSpace(c.MaxAge) == "" {
		return DefaultRepositoryCacheMaxAge
	}
	d, err := time.ParseDuration(c.MaxAge)
	if err != nil || d < 0 {
		return DefaultRepositoryCacheMaxAge
	}
	return d
}

// ValidateRepositoryCache checks repository_cache.max_age and keep_idle.
func ValidateRepositoryCache(cfg *Config) error {
	if cfg == nil {
		return nil
	}
	if strings.TrimSpace(cfg.RepositoryCache.MaxAge) != "" {
		if d, err := time.ParseDuration(cfg.RepositoryCache.MaxAge); err != nil || d < 0 {
			return fmt.Errorf("repository_cache.max_age must be a duration such as 5m, or 0s to fetch for every job")
		}
	}
	if strings.TrimSpace(cfg.RepositoryCache.KeepIdle) != "" {
		if _, err := parseKeepIdle(cfg.RepositoryCache.KeepIdle); err != nil {
			return fmt.Errorf("repository_cache.keep_idle must be a duration such as 7d or 36h, or 0 to keep job clones until removed: %w", err)
		}
	}
	return nil
}

// The values of engram.enabled.
const (
	EngramAuto = "auto"
	EngramOn   = "on"
	EngramOff  = "off"
)

// EngramConfig is whether Legato offers to start agents as engrams, and
// which engram binary it runs.
type EngramConfig struct {
	// Enabled is auto (on when engram answers; the default), on (the same,
	// with a failed probe reported as an error) or off (nothing engram is
	// shown).
	Enabled string `yaml:"enabled"`
	// Command is the engram binary; engram on PATH when empty.
	Command string `yaml:"command"`
}

// UpdatesConfig is how this Legato takes new releases.
type UpdatesConfig struct {
	// Mode is auto, ask (the default when empty) or off.
	Mode string `yaml:"mode"`
	// Claude is how Legato keeps its own Claude Code.
	Claude UpdatesClaudeConfig `yaml:"claude"`
}

// CodeEvalConfig is how Legato keeps CodeEval.
type CodeEvalConfig struct {
	// Updates is auto, ask (the default when empty) or off.
	Updates string `yaml:"updates"`
}

// UpdatesClaudeConfig is Legato's own Claude Code.
type UpdatesClaudeConfig struct {
	// Channel is the release channel followed: stable (the default when
	// empty) or latest.
	Channel string `yaml:"channel"`
	// Command is the operator's own claude, used instead of Legato's: an
	// absolute path or a command on PATH. Empty, Legato keeps its own.
	Command string `yaml:"command"`
}

// UsageConfig is reading the subscriptions' usage limits.
type UsageConfig struct {
	Profiles []UsageProfile `yaml:"profiles" json:"profiles"`
	Rules    []UsageRule    `yaml:"rules" json:"rules"`
	// Repositories give the profile new work in a repository starts from
	// (its baseline) in place of FallbackProfile. See RepositoryDefault.
	Repositories    []UsageRepositoryDefault `yaml:"repositories" json:"repositories"`
	FallbackProfile string                   `yaml:"fallback_profile" json:"fallback_profile"`
	Claude          UsageProviderConfig      `yaml:"claude" json:"claude"`
	Codex           UsageProviderConfig      `yaml:"codex" json:"codex"`
	OpenCode        UsageOpenCodeConfig      `yaml:"opencode" json:"opencode"`
	Antigravity     UsageOptInConfig         `yaml:"antigravity" json:"antigravity"`
	// PollInterval is how often each is read: a Go duration of at least
	// MinUsagePollInterval, DefaultUsagePollInterval when empty.
	PollInterval string `yaml:"poll_interval" json:"poll_interval"`
	// Prices are what models' tokens cost, for the estimated cost of token
	// usage; they add to and replace the defaults (Price).
	Prices    []UsagePrice         `yaml:"prices" json:"prices"`
	Retention UsageRetentionConfig `yaml:"retention" json:"retention"`
}

// UsageProviderConfig is whether one provider's usage is read.
type UsageProviderConfig struct {
	// Enabled is true when unset.
	Enabled *bool `yaml:"enabled" json:"enabled"`
}

// IsEnabled says whether the provider's usage is read.
func (p UsageProviderConfig) IsEnabled() bool { return p.Enabled == nil || *p.Enabled }

// UsageOpenCodeConfig is the OpenCode Go provider: opt-in, because it needs
// a configured API key and asks an external service.
type UsageOpenCodeConfig struct {
	// Enabled is false when unset.
	Enabled *bool `yaml:"enabled" json:"enabled"`
	// APIKey is the name of a secret holding the OpenCode Go API key
	// (legato://<name> or op://<vault>/<item>/<field>), or the key itself
	// where config.yaml substitutes ${ENV}. The settings machinery resolves
	// a saved name at process start.
	APIKey string `yaml:"api_key" json:"api_key"`
}

// UsageOptInConfig is a provider read only when turned on: Antigravity's,
// since `agy usage` may run a model turn on the account each time.
type UsageOptInConfig struct {
	// Enabled is false when unset.
	Enabled *bool `yaml:"enabled" json:"enabled"`
}

// IsEnabled says whether the provider's usage is read.
func (p UsageOptInConfig) IsEnabled() bool { return p.Enabled != nil && *p.Enabled }

// IsEnabled says whether OpenCode Go's usage is read.
func (p UsageOpenCodeConfig) IsEnabled() bool { return p.Enabled != nil && *p.Enabled }

// Subscription usage polling bounds.
const (
	DefaultUsagePollInterval = 5 * time.Minute
	MinUsagePollInterval     = 2 * time.Minute
)

// PollIntervalDuration is the poll interval: DefaultUsagePollInterval when
// unset or not a duration.
func (u UsageConfig) PollIntervalDuration() time.Duration {
	if d, err := time.ParseDuration(u.PollInterval); err == nil && d > 0 {
		return max(d, MinUsagePollInterval)
	}
	return DefaultUsagePollInterval
}

// checkUsagePollInterval refuses an interval under two minutes.
func checkUsagePollInterval(v any) error {
	s := strings.TrimSpace(v.(string))
	if s == "" {
		return nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("must be a duration such as 5m")
	}
	if d < MinUsagePollInterval {
		return fmt.Errorf("must be at least %s", MinUsagePollInterval)
	}
	return nil
}

// ReeveConfig is the Reeve's defaults: the agent tool a session runs, its
// model or tier, and launch arguments. See docs/ai/reeve.md.
type ReeveConfig struct {
	// Name is what this instance's Reeve is called where the UI would say
	// "the Reeve"; empty keeps "the Reeve". Plain text (CheckReeveName).
	Name       string   `yaml:"name"`
	Agent      string   `yaml:"agent"`
	Account    string   `yaml:"account"`
	Model      string   `yaml:"model"`
	LaunchArgs []string `yaml:"launch_args"`
	// IdleTimeout is how long a session may be idle before it is
	// suspended: a Go duration, 2h when empty.
	IdleTimeout string `yaml:"idle_timeout"`
	// Levels is what each class of change needs; Rules raise or lower it
	// for the calls they match. Both are the Reeve's own rules: changed
	// only with a signed approval.
	Levels ReeveLevels `yaml:"levels"`
	Rules  []ReeveRule `yaml:"rules"`
	// HostOperations offers the Reeve host_shell, edit_file and
	// manage_service. On when unset; one of its own rules.
	HostOperations *bool `yaml:"host_operations"`
	// HostOperationsAuto runs host operations that are not as root at once,
	// with no approval asked: the Reeve can then run any command as
	// Legato's user. Off when unset; one of its own rules.
	HostOperationsAuto *bool `yaml:"host_operations_auto"`
	// HostTimeout bounds one host command (10m when empty);
	// HostOutputCap is how much of its output the Reeve is given (64 KiB
	// when 0), the rest kept in a file it can read.
	HostTimeout   string `yaml:"host_timeout"`
	HostOutputCap int    `yaml:"host_output_cap"`
	// Peer is what a message from another instance's Reeve does when no
	// session runs: start (the default), ask a person first, or refuse.
	// One of the Reeve's own rules.
	Peer string `yaml:"peer"`
	// Voice lets the Reeve speak out loud (its speak tool).
	Voice ReeveVoiceConfig `yaml:"voice"`
	// Watch is how the Reeve watches agents (docs/ai/reeve.md § Watching
	// agents).
	Watch ReeveWatchConfig `yaml:"watch"`
}

// ReeveWatchConfig is how the Reeve watches agents and is woken by them.
type ReeveWatchConfig struct {
	// Settle is how long an agent must stay idle or in the background
	// before the Reeve is told: a Go duration, 30s when empty.
	Settle string `yaml:"settle"`
	// Started watches every agent the Reeve starts or messages. On when
	// unset.
	Started *bool `yaml:"started"`
	// Wake starts or resumes the Reeve to tell it what a watched agent
	// did; off, the events wait for its next session.
	Wake bool `yaml:"wake"`
}

// ReeveVoiceConfig is the Reeve's voice: a command that makes a line's
// audio, and a player that plays it, both run by Legato on its host. See
// docs/ai/reeve.md § Voice.
type ReeveVoiceConfig struct {
	// Enabled offers the speak tool; off, it also mutes the queue.
	Enabled bool `yaml:"enabled"`
	// Command is run as <command> "<text>" <out-file> and writes the
	// line's audio to <out-file>.
	Command string `yaml:"command"`
	// Credential names a credential Legato gives the command in
	// CredentialEnv (<NAME>_API_KEY when empty).
	Credential    string `yaml:"credential"`
	CredentialEnv string `yaml:"credential_env"`
	// Player plays the file, named after it; pw-play, else ffplay, when
	// empty.
	Player string `yaml:"player"`
	// Pause is the quiet that ends a spoken turn (1s when empty,
	// 0.3–2s); FollowUp how long the voice listens for a reply after the
	// Reeve has spoken (6s when empty, 0 for a single turn); Partials
	// transcribes the words so far while the person speaks (on when unset).
	Pause    string `yaml:"pause"`
	FollowUp string `yaml:"follow_up"`
	Partials *bool  `yaml:"partials"`
	// QuietHours, as 22:00-07:00 in this machine's local time, keeps lines
	// off the host's speakers; empty for none.
	QuietHours string `yaml:"quiet_hours"`
}

// ParseQuietHours reads a range of hours, as 22:00-07:00, into minutes
// after midnight.
func ParseQuietHours(s string) (from, to int, err error) {
	start, end, ok := strings.Cut(strings.TrimSpace(s), "-")
	if !ok {
		return 0, 0, errors.New("want a range such as 22:00-07:00")
	}
	minutes := func(v string) (int, error) {
		t, err := time.Parse("15:04", strings.TrimSpace(v))
		if err != nil {
			return 0, fmt.Errorf("%q is not a time such as 07:00", strings.TrimSpace(v))
		}
		return t.Hour()*60 + t.Minute(), nil
	}
	if from, err = minutes(start); err != nil {
		return 0, 0, err
	}
	if to, err = minutes(end); err != nil {
		return 0, 0, err
	}
	if from == to {
		return 0, 0, errors.New("the range starts and ends at the same time")
	}
	return from, to, nil
}

// QuietAt reports whether t, in local time, is in the quiet hours.
func (c ReeveVoiceConfig) QuietAt(t time.Time) bool {
	if strings.TrimSpace(c.QuietHours) == "" {
		return false
	}
	from, to, err := ParseQuietHours(c.QuietHours)
	if err != nil {
		return false
	}
	t = t.Local()
	now := t.Hour()*60 + t.Minute()
	if from < to {
		return now >= from && now < to
	}
	return now >= from || now < to
}

// Hands-free voice's pause bounds and defaults.
const (
	DefaultVoicePause    = time.Second
	MinVoicePause        = 300 * time.Millisecond
	MaxVoicePause        = 2 * time.Second
	DefaultVoiceFollowUp = 6 * time.Second
)

// PauseDuration is the quiet that ends a spoken turn, kept to 0.3–2s.
func (c ReeveVoiceConfig) PauseDuration() time.Duration {
	d, err := time.ParseDuration(strings.TrimSpace(c.Pause))
	switch {
	case err != nil || d <= 0:
		return DefaultVoicePause
	case d < MinVoicePause:
		return MinVoicePause
	case d > MaxVoicePause:
		return MaxVoicePause
	}
	return d
}

// FollowUpDuration is how long the voice listens for a reply; 0 is a
// single turn.
func (c ReeveVoiceConfig) FollowUpDuration() time.Duration {
	v := strings.TrimSpace(c.FollowUp)
	if v == "0" {
		return 0
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		return DefaultVoiceFollowUp
	}
	return d
}

// PartialsOn reports whether the words so far are transcribed while the
// person speaks (the default).
func (c ReeveVoiceConfig) PartialsOn() bool { return c.Partials == nil || *c.Partials }

// CredentialVariable is the variable the voice command gets its
// credential in: CredentialEnv, else the credential's name in capitals
// with _API_KEY.
func (c ReeveVoiceConfig) CredentialVariable() string {
	if v := strings.TrimSpace(c.CredentialEnv); v != "" {
		return v
	}
	name := strings.ToUpper(strings.NewReplacer("-", "_", ".", "_", " ", "_").Replace(strings.TrimSpace(c.Credential)))
	return name + "_API_KEY"
}

// HostOperationsOn reports whether host operations are on (the default).
func (c ReeveConfig) HostOperationsOn() bool { return c.HostOperations == nil || *c.HostOperations }

// HostOperationsAutoOn reports whether host operations not as root run
// without an approval (off by default, and never while host operations
// are off).
func (c ReeveConfig) HostOperationsAutoOn() bool {
	return c.HostOperationsOn() && c.HostOperationsAuto != nil && *c.HostOperationsAuto
}

// HostCommandTimeout is how long one host command may run.
func (c ReeveConfig) HostCommandTimeout() time.Duration {
	if d, err := time.ParseDuration(c.HostTimeout); err == nil && d > 0 {
		return d
	}
	return 10 * time.Minute
}

// HostOutputLimit is how much of a host command's output the Reeve gets.
func (c ReeveConfig) HostOutputLimit() int {
	if c.HostOutputCap > 0 {
		return c.HostOutputCap
	}
	return 64 << 10
}

// ReeveLevels is the level of each class: auto (runs at once, no
// approval asked), approve (a tap), signed (an enrolled device), verified
// (signed, with a fingerprint or a PIN). Risky may also be default (the
// default): signed once a device is enrolled, else approve. In
// config.yaml, risky: auto is read as default, its meaning before auto
// was a level.
type ReeveLevels struct {
	Change string `yaml:"change"`
	Risky  string `yaml:"risky"`
}

// ReeveRule sets the level of the calls a pattern matches: METHOD /path
// with * for any run of characters (POST /api/tasks*), or a legato
// subcommand (legato integration *).
type ReeveRule struct {
	Pattern string `yaml:"pattern"`
	Level   string `yaml:"level"`
}

// WatchSettle is how long a watched agent must stay idle
// before the Reeve is told: 30s when empty or not a duration.
func (c ReeveConfig) WatchSettle() time.Duration {
	if d, err := time.ParseDuration(c.Watch.Settle); err == nil && d > 0 {
		return d
	}
	return 30 * time.Second
}

// WatchStarted says whether the agents the Reeve starts are watched: on
// unless set off.
func (c ReeveConfig) WatchStarted() bool {
	return c.Watch.Started == nil || *c.Watch.Started
}

// ReeveIdleTimeout is the Reeve's idle time before a session is suspended.
func (c ReeveConfig) ReeveIdleTimeout() time.Duration {
	if d, err := time.ParseDuration(c.IdleTimeout); err == nil && d > 0 {
		return d
	}
	return 2 * time.Hour
}

// DefaultAgentTool is the agent tool Legato starts when a spawn names none:
// agents.default_tool, else swarm.worker.agent (which was the global default
// before the setting existed), else "" for the caller's own default.
func (c *Config) DefaultAgentTool() string {
	if c.Agents.DefaultTool != "" {
		return c.Agents.DefaultTool
	}
	return c.Swarm.Worker.Agent
}
