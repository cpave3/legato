package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/acpbridge"
	"github.com/cpave3/legato/internal/engine/chimera"
	"github.com/cpave3/legato/internal/engine/sandbox"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/engine/swarm"
	enginetmux "github.com/cpave3/legato/internal/engine/tmux"
)

// TmuxManager abstracts tmux operations for testability.
type TmuxManager interface {
	Spawn(name, workDir string, width, height int, envVars ...string) error
	Kill(name string) error
	Capture(name string) (string, error)
	CaptureWithEscapes(name string) (string, error)
	Attach(name string) *exec.Cmd
	ListSessions() ([]string, error)
	IsAlive(name string) (bool, error)
	SendKeys(name, keys string) error
	SendKey(name, key string) error
	SendKeysLine(name, line string) error
	SendKeysMultiline(name, payload string) error
	// RunInPane replaces the process of the session's pane with argv: how
	// an agent is launched (paneLaunch), never by typing into a shell.
	RunInPane(name string, argv []string, envVars ...string) error
	PipeOutput(name string) (io.Reader, func(), error)
	SetEnv(sessionName, key, value string) error
	SetOption(sessionName, key, value string) error
	PaneCommands() (map[string]string, error)
	ShellReturned(name string) (bool, error)
}

// AgentSession represents a running or completed agent session.
// RunCard is a board card a workflow run is for: its ID, the key a person
// knows it by (its ticket's, else its ID) and its title.
type RunCard struct {
	TaskID string `json:"task_id"`
	Key    string `json:"key"`
	Title  string `json:"title"`
}

type AgentSession struct {
	ID                int
	TaskID            string // backing task used for session controls
	ExecutionID       string
	AttributionTaskID string // user-facing task this execution concerns
	ExecutionKind     string
	WorkflowRunID     string
	// WorkflowAttemptID is the step attempt that started it, with
	// WorkflowRunID.
	WorkflowAttemptID string
	// RunCard is the card a workflow run is for when this agent works on
	// the run's own task (a step's agent, the run's reviewer), nil
	// otherwise: the run's task is named after the run, not the card.
	RunCard *RunCard
	// Engram is the engram the agent runs as, "" for none.
	Engram        string
	Title         string
	Group         string
	TmuxSession   string
	Command       string
	AgentKind     string
	Account       string
	AccountLabel  string
	Status        string
	Activity      string // "working", "waiting", "error", or "" (idle)
	Role          string // "conductor", "" for non-swarm, or worker role label
	ParentTaskID  string // when set, this session belongs to a swarm
	SubtaskID     string // when set, this session is a swarm worker
	StartedAt     time.Time
	EndedAt       *time.Time
	NotifyEnabled bool

	// Swarm worker metadata, hydrated from the subtask row.
	Description string
	Prompt      string   // per-worker instructions (initial brief)
	Scope       []string // file globs
	// Sandboxed is true when the agent runs in Legato's sandbox.
	Sandboxed bool
	// DockerHostNetwork is true when its containers may use the host's
	// network through its filtered Docker socket.
	DockerHostNetwork bool
	// StartKind is what started it, "" for an agent from before that was
	// recorded.
	StartKind StartKind
	// Slot is the task's agent slot it runs in: "main", or a named slot
	// such as "reviewer". A named slot's row has the agent ID
	// <task>_<slot> as TaskID, so every action on the row reaches it.
	Slot string
	// CardTaskID is the task the agent's slot belongs to.
	CardTaskID string
	// Reeve is true for the agent of this Legato itself.
	Reeve bool
	// Eval is true for an eval's agent (LEG-923): one whose execution an
	// eval marked, or that runs on or concerns an eval task (IsEval). Agent
	// lists tag it "Eval".
	Eval bool
	// ReeveName is the Reeve's name (reeve.name) on the Reeve's agent, ""
	// when it has none; its Title is then the name.
	ReeveName string
	// BackgroundJobs is what a running agent started that still runs and
	// will wake it (see docs/ai/agent-states.md); none for an ended one.
	BackgroundJobs []BackgroundJob
	// BackgroundShells are the background shells its mod reported, running
	// and ended (Chimera); a Claude Code agent's are served by its bridge.
	BackgroundShells []store.BackgroundShell
	// HookGate is what a running agent's held Stop waits on, for display
	// ("checking codeeval"; docs/ai/managed-hooks.md § The stop hold); ""
	// when none is held. Never an activity: the agent shows working.
	HookGate string
	// WorkingDir is the directory the agent was started in: the
	// execution's working directory (a job clone, a worktree or a folder).
	WorkingDir string
	// CloneRepo and CloneBranch are the job clone at WorkingDir, when it is
	// one: its repository and the branch it was made on.
	CloneID     int64
	CloneRepo   string
	CloneBranch string
	// OpenItems counts the agent's open operator items (for_operator), and
	// OpenDoneItems those of them that are done notes. Activity stays what
	// its agent tool reports; see Glance.
	OpenItems     int
	OpenDoneItems int
	// PlanPending is true for a task's main slot when the task has a
	// Legato plan proposed to the operator or a swarm plan pending.
	PlanPending bool
	// Stage is its place's stage ("" when none is recorded), StageReason
	// why, StageSource what set it, StageSince when it got there. See
	// WorkStageService.
	Stage       string
	StageReason string
	StageSource string
	StageSince  *time.Time
	// ReeveWaitSince is when the agent asked the Reeve something it has not
	// answered yet (nor the operator taken a turn), nil for no wait;
	// ReeveWait is that wait's state (ReeveWaitOpen, ReeveWaitUnanswered).
	ReeveWaitSince *time.Time
	ReeveWait      string
}

// NeedsOperator says whether a running agent waits on the operator: its
// glance is Needs you.
func (a AgentSession) NeedsOperator() bool {
	return a.Glance() == GlanceNeedsYou
}

// ShownActivity is the board strip's activity word: waiting for a running
// agent with an open operator item that is not a done note, unless it is in
// error. Grouping uses Glance.
func (a AgentSession) ShownActivity() string {
	if a.Status == "running" && a.OpenItems > a.OpenDoneItems && a.Activity != store.ActivityError {
		return store.ActivityWaiting
	}
	return a.Activity
}

// BackgroundJob is one thing an agent started that still runs and will wake
// it: Kind bash, monitor, subagent or cron, with a Label saying what it is.
type BackgroundJob = store.BackgroundJob

// AgentPeer describes one live, routable agent sharing a Git worktree.
type AgentPeer struct {
	TaskID      string `json:"task_id"`
	ExecutionID string `json:"execution_id"`
	Title       string `json:"title"`
	Kind        string `json:"kind"`
	Role        string `json:"role,omitempty"`
	Activity    string `json:"activity"`
	WorkingDir  string `json:"working_dir"`
	// Slot is set for an agent in a named slot of its task (a reviewer);
	// ReadOnly for one that can only look, which is never messaged.
	Slot     string `json:"slot,omitempty"`
	ReadOnly bool   `json:"read_only,omitempty"`
}

// AgentDeliveryFailure records one peer that could not receive a message.
type AgentDeliveryFailure struct {
	TaskID string `json:"task_id"`
	Error  string `json:"error"`
}

// AgentBroadcastResult preserves partial success across a directory broadcast.
type AgentBroadcastResult struct {
	Delivered []string               `json:"delivered"`
	Failed    []AgentDeliveryFailure `json:"failed"`
}

// DurationData holds aggregated state durations for a task.
type DurationData struct {
	Working time.Duration
	Waiting time.Duration
	Error   time.Duration
}

// AgentSpawnOptions controls per-spawn behavior — used by swarm orchestration
// to inject role tags, scope-based conflict checks, a role system prompt, and
// the per-worker initial brief that the launch command delivers.
type AgentSpawnOptions struct {
	// Start is what starts the agent. Every caller names one
	// (TestEveryAgentStartNamesItsKind); a start without is StartUnknown.
	Start StartKind
	// Label names this agent in lists in place of its task's title (an
	// agent.run step's with.name); kept on its execution.
	Label        string
	Role         string   // free-form role label (e.g. "conductor", "backend"); "" for non-swarm
	ParentTaskID string   // parent task ID when spawning a swarm sub-task
	SubtaskID    string   // sub-task ID being assigned
	Scope        []string // scope globs for conflict checks
	WorkingDir   string   // override for tmux session working directory; falls back to agent service workDir
	// WorkingDirDefaulted says the caller filled WorkingDir with its own
	// default folder, not one the operator chose: usage defaults never read
	// a repository from it.
	WorkingDirDefaulted bool
	// Repo, a GitHub repository (owner/name), makes the agent work in a
	// fresh clone of it at Ref (the default branch when empty) made for
	// its execution, instead of WorkingDir.
	Repo string
	Ref  string
	// Clone, a job clone's ID, makes the agent work in that clone, which
	// another task made: the next branch of a stack in the same folder.
	// Without it, a task with a clone of Repo works in that one again.
	Clone int64
	// OwnClone asks for a fresh clone of Repo even when the task has one
	// (a version 2 workflow step: clones are explicit, LEG-485).
	OwnClone bool
	// Branch is the branch the clone ends on. A new clone: GitHub's branch
	// of that name when there is one, else a new one made at Ref, and
	// legato/<task id> when empty, which the GitHub credential lets agents
	// push. A clone that exists: a new branch at the commit it has checked
	// out, and the branch it is on when empty.
	Branch           string
	AgentKind        string                      // adapter name to use; "" → default adapter
	Account          string                      `json:"account,omitempty"` // local Claude account; empty uses the unchanged default
	AccountIdentity  *store.AgentAccountIdentity `json:"-"`                 // internal: frozen identity on resume
	Model            string                      // direct model selector; "" → adapter default
	Tier             string                      // adapter tier name (selects per-tier launch_args from cfg.Adapters.<kind>.tiers); "" → base launch_args only
	Brief            string                      // the per-worker initial brief; conductors leave this empty
	StrictScope      bool                        // when true, scope conflicts hard-block the spawn; otherwise advisory
	SessionPolicy    string                      // new or resume; Chimera also supports its internal error collision policy
	ResumeSessionID  string                      // saved provider conversation ID
	ResumeWorkingDir string                      // saved native conversation directory
	ResumeStorageDir string                      // provider's transcript storage directory
	Ephemeral        bool                        // internal: omit task-linked session identity
	Assignment       string                      // standalone workflow assignment; distinct from swarm role prompts
	ExtraEnv         map[string]string           // trusted Legato-owned workflow identity values

	// UsageProfile names the usage profile the agent's tool, tier and
	// account come from, whatever profile is active: an eval's profile
	// variant (LEG-918). AgentKind, Tier and Account are left empty with it.
	UsageProfile string `json:"usage_profile,omitempty"`

	// ResumeAccount moves a resumed Claude Code conversation to this
	// Claude account ("default" for the implicit one): its files are
	// copied into that account's folder, and it resumes there. Empty
	// keeps the account it ran on.
	ResumeAccount string `json:"-"`
	// accountMove is the move ResumeAccount asks for, as the resume
	// worked it out; the spawn copies the conversation once it starts.
	accountMove *accountMove
	// hostNetworkOff is set when the operator restarts the agent without
	// the host network: its repository's grant does not give it back.
	hostNetworkOff bool
	// hostNetworkKept is set when DockerHostNetwork is carried from the
	// agent's last run (a reload or a resume), not asked for: where a
	// request would be refused it is dropped instead, and the repository's
	// grant gives it back while the repository is listed.
	hostNetworkKept bool
	// Holder is the name the agent claims and closes its ticket under
	// (LEGATO_HOLDER): a handed-off agent's is the main's task ID, which a
	// tracker's holder rule prefers over LEGATO_TASK_ID.
	Holder            string
	ExecutionKind     string // reporting execution kind; defaults from workflow/swarm context
	AttributionTaskID string // user-facing reporting task; defaults to taskID
	WorkflowRunID     string // owning workflow run, when applicable
	// Prompt is the agent's first message, sent once it can take one (after
	// the brief kickoff when there is one). Blank sends nothing.
	Prompt string
	// Unsandboxed starts this agent outside Legato's sandbox when it is on.
	// Swarm and workflow agents ignore it: they are always sandboxed.
	Unsandboxed bool
	// DockerHostNetwork lets this agent's containers and builds use the
	// host's network through its filtered Docker socket. Only for an agent
	// the operator starts in the sandbox with Docker in it: anything else
	// asking for it is refused (ErrDockerHostNetwork), never ignored.
	DockerHostNetwork bool
	// LaunchPrompt replaces the general launch prompt (the Reeve's): no
	// repository guidance, review prompt or learnings are added to it.
	LaunchPrompt string
	// LaunchArgs are added to the agent tool's launch command, after its
	// adapter's own (the Reeve's reeve.launch_args).
	LaunchArgs []string
	// Unattended starts an agent nobody watches (a handed-off task's): in
	// Legato's sandbox whatever Unsandboxed says, with its tool's own
	// permission prompts off (PromptsOffAdapter). It is refused when the
	// sandbox is off or the tool cannot turn its prompts off.
	Unattended bool
	// ReadOnlyCheckout starts an agent that may look but not change (a
	// find-out delegation): sandboxed whatever Unsandboxed says, with its
	// working directory and git folder read-only, and its execution marked so
	// the credential broker refuses its pushes and pull request writes.
	ReadOnlyCheckout bool
	// ThrowawayCheckout, with ReadOnlyCheckout, shows the checkout beneath
	// a throwaway layer, so the agent can build and run tests and nothing
	// it writes reaches the host (a reviewer). Where the sandbox has no
	// overlays the checkout is plain read-only (CheckoutOverlayProber).
	ThrowawayCheckout bool
	// Branches is what a handed-off task's session is told of its
	// branches, in place of the ordinary legato/<task id>-… guidance; zero
	// for any other session.
	Branches SessionBranches
	// PushedBranch says Branch is already on GitHub (a handoff that starts
	// from a pushed branch): the clone checks out GitHub's branch, and the
	// spawn fails with ErrBranchNotOnGitHub rather than make a new one.
	PushedBranch      bool
	WorkflowAttemptID string     // owning workflow attempt, when applicable
	SwarmID           string     // owning swarm parent ID, when applicable
	Resources         []Resource // files and folders the agent is given: granted to Chimera, listed in every launch prompt
	// HandoffPurpose is a handed-off task's purpose (HandoffMakeChange,
	// HandoffFindOut), for the capabilities its agent is given; "" for any
	// other session.
	HandoffPurpose string
	// HooksOff names managed hooks this agent is not given (hooks_off on
	// the spawn routes): recorded off:spawn, with a chosen-off row of
	// source spawn. A name that is no managed hook is ignored, with a note.
	HooksOff []string
	// ChosenHooksOff are the managed hooks others turn off for this agent: a
	// workflow step, its workflow, a handoff's main. Each is recorded with
	// its source, and a relaunch carries them.
	ChosenHooksOff []ManagedHookOffChoice
	// Usage is what the agent's token usage is for, when its task and
	// workflow do not say (a review pass); nil for any other.
	Usage *store.UsageSpan `json:"-"`
	// Blind starts an agent that sees only what it is given (LEG-762): a
	// goldfish critic of the refine workflow. It runs in Legato's sandbox
	// (refused where it is off, ErrBlindNeedsSandbox) with its working
	// directory as its only work, none of its tool's other conversations,
	// no resources, skills, managed hooks, credentials or peers, its own
	// LaunchPrompt alone, and its execution marked blind and read-only, so
	// the broker and Legato's MCP server serve it only what its tool and
	// its workflow step need. A tool Legato cannot blind is refused
	// (ErrBlindUnsupported). See sandbox_blind.go.
	Blind bool
	// EvalMark starts a trial's agent (LEG-921, spec LEG-905):
	// store.ExecutionEvalShadow for a shadow run's, store.ExecutionEvalTrial
	// for a pure trial's, recorded on its execution beside read_only. A
	// trial's agent runs only in Legato's sandbox, and the credential broker
	// lets it only read through auto rules, never asking (credential_trial.go).
	// A shadow's must also be Unattended on a ReadOnlyCheckout that is a
	// ThrowawayCheckout, with no engram and no resumed conversation; Legato's
	// MCP server offers it the shadow set and the host broker little else.
	// "" for any other agent.
	EvalMark string
	// BlindRepository is the bare clone in Legato's repository cache a
	// blind agent may read (the refine workflow's repo_access); "" for none.
	BlindRepository string
	// Slot is the task's agent slot the agent runs in: "" or "main" for the
	// main slot, a name such as "reviewer" for a named one, which only
	// Legato's own services start. Each slot keeps its own tmux session,
	// execution and saved conversation.
	Slot string
	// Engram starts the agent as that engram (docs/ai/engram.md): its boot
	// packet first in the launch prompt, ENGRAM_* in its environment. A
	// boot that fails starts the agent without it, unless EngramRequired.
	Engram string
	// EngramSession is the engram session a resumed conversation keeps
	// (from the execution it resumes); found from the task when empty.
	EngramSession string
	// EngramRequired fails the spawn, before anything starts, when the
	// engram is not one engram lists (a workflow step's).
	EngramRequired bool
	// EngramHome keeps the engram in a store of its own (ENGRAM_HOME): the
	// Reeve's. "" is the person's store.
	EngramHome string
	// EngramSeed issues the engram with this seed when its store does not
	// have it yet.
	EngramSeed string
	// EngramMissing is what stands first in the launch prompt, in place of
	// the packet, when the engram did not boot (the Reeve's line); nil adds
	// nothing.
	EngramMissing func(reason string) string
}

// AgentSpawnConflict describes a scope-overlap warning encountered at spawn time.
// It is returned alongside a non-error from SpawnAgent when StrictScope is false
// and the spawn proceeds. Callers (e.g. SwarmService) can use it to deliver an
// advisory `[swarm event] scope warning` to the conductor.
type AgentSpawnConflict struct {
	SiblingSubtaskID string
	SiblingTitle     string
	Files            []string
}

// AgentService manages agent session lifecycle.
type AgentService interface {
	SpawnAgent(ctx context.Context, taskID string, width, height int, opts ...AgentSpawnOptions) error
	KillAgent(ctx context.Context, taskID string) error
	SetTaskGroup(ctx context.Context, taskID string, group *string) error
	ListAgents(ctx context.Context) ([]AgentSession, error)
	ListAgentsByParent(ctx context.Context, parentTaskID string) ([]AgentSession, error)
	ReconcileSessions(ctx context.Context) error
	CaptureOutput(ctx context.Context, taskID string) (string, error)
	AttachCmd(ctx context.Context, taskID string) (*exec.Cmd, error)
	// GetTaskDurations is how long each task's agents worked, waited and
	// erred, over every slot: a card's totals.
	GetTaskDurations(ctx context.Context, taskIDs []string) (map[string]DurationData, error)
	// GetAgentDurations is the same for agents, by agent ID (an agents list
	// row's TaskID: <task> for the main slot, <task>_<slot> for a named one),
	// each over its own slot's executions only (LEG-1052).
	GetAgentDurations(ctx context.Context, agentIDs []string) (map[string]DurationData, error)
	GetAgentSummary(ctx context.Context, excludeTaskID string) (working, waiting, errors, idle int, err error)
	SetAgentActivity(ctx context.Context, taskID, activity, workingDir string) error
	SpawnEphemeralAgent(ctx context.Context, title string, width, height int, opts ...AgentSpawnOptions) error
	LastSpawnConflicts() []AgentSpawnConflict
	RegisteredAdapters() []string
	DefaultAdapter() string
	// NewWorkDefaults are the defaults for new work in a repository
	// (host/owner/name; "" for none, which is the global policy).
	NewWorkDefaults(ctx context.Context, repo string) (NewWorkDefaults, error)
	// NewWorkDefaultsFor are the defaults a spawn of the task with these
	// options would take, for the repository it would work in.
	NewWorkDefaultsFor(ctx context.Context, taskID string, opt AgentSpawnOptions) (NewWorkDefaults, error)
	// AdapterFor returns the AIToolAdapter for the given kind, or nil if none
	// is registered (e.g. kind "shell"). Empty kind resolves to the default.
	AdapterFor(kind string) AIToolAdapter
	// GetStateTimeline returns bucketed state labels for one agent over a
	// window, by agent ID (<task>, or <task>_<slot> for a named slot): its
	// slot's executions only (LEG-1052).
	GetStateTimeline(ctx context.Context, agentID string, window time.Duration, buckets int) ([]string, error)
	// SetTaskNotifyEnabled toggles push notifications for a task.
	SetTaskNotifyEnabled(ctx context.Context, taskID string, enabled bool) error
	// GetTaskNotifyEnabled returns whether push notifications are enabled for a task.
	GetTaskNotifyEnabled(ctx context.Context, taskID string) (bool, error)
	GetTaskResumeSession(ctx context.Context, taskID, agentKind string) (*TaskResumeSession, error)
	DiscoverChimera(ctx context.Context, taskID string) error
	// ListPeers returns live agents sharing the caller's Git worktree. An
	// explicit directory overrides lookup from taskID/executionID.
	ListPeers(ctx context.Context, taskID, executionID, directory string) ([]AgentPeer, error)
	SendPeerMessage(ctx context.Context, senderTaskID, recipientTaskID, message string) error
	BroadcastToPeers(ctx context.Context, taskID, executionID, directory, message string) (AgentBroadcastResult, error)
	// SendMessage delivers a text message to the agent through the
	// appropriate interaction adapter (tmux send-keys or Chimera HTTP).
	SendMessage(ctx context.Context, taskID, message string) error
	// Interrupt sends an interrupt to the agent's active turn.
	InterruptAgent(ctx context.Context, taskID string) error
	// ResolvePermission resolves a pending permission request for the
	// agent. Only applies to agents with structured permissions (Chimera).
	ResolvePermission(ctx context.Context, taskID, requestID string, action PermissionAction) error
	// AnswerQuestion answers a question the agent put to the person. Only
	// applies to agents driven through a native endpoint.
	AnswerQuestion(ctx context.Context, taskID, requestID string, answer QuestionAnswer) error
	// HasChimeraEndpoint returns true if the agent has a discovered Chimera
	// endpoint, meaning the web UI should render the structured panel
	// instead of the xterm terminal.
	HasChimeraEndpoint(ctx context.Context, taskID string) bool
	// GetAgentSession returns the raw agent session for the given task.
	// Used by the web server to proxy Chimera snapshot/SSE endpoints.
	// The returned session's ChimeraEndpoint is private and must not be
	// exposed in API DTOs.
	GetAgentSession(ctx context.Context, taskID string) (*store.AgentSession, error)
}

// AgentMessageQueuer is implemented by agent services that can defer a
// message until the agent reaches a supported step boundary.
type AgentMessageQueuer interface {
	QueueMessage(ctx context.Context, taskID, message string) error
}

// LearningPromptProvider is the narrow launch-time dependency used to resolve
// durable standing context without coupling AgentService to LearningService.
type LearningPromptProvider interface {
	CompileLearningPrompt(context.Context, LearningPromptCompileInput) (*CompiledLearningPrompt, error)
}

type agentService struct {
	newWorkDefaults          func(context.Context, string) (NewWorkDefaults, error)
	usageProfile             func(context.Context, string) (NewWorkDefaults, error)
	newWorkInspector         CheckoutInspector
	claudeAccounts           []config.ClaudeAccount
	claudeManagedSettingsDir string
	accountDataDir           string
	toolCheck                func(ctx context.Context, tool string) error
	toolVersion              func(ctx context.Context, tool string) string
	capabilities             CapabilitySource
	managedHooks             HookSource
	capabilityFolders        CapabilityFolders
	interruptedMu            sync.Mutex
	interruptedRoutes        []InterruptedResumeRoute
	handedOff                HandedOffAgents
	resourceResolver         ResourceResolver
	interruptedListeners     []func()
	sessionEnvMu             sync.Mutex
	sessionEnv               SessionEnvProvider // credential channels; nil without any
	brokerEnv                SessionEnvProvider // the host broker's socket and a token; nil without one
	repos                    JobCloner          // makes clones for agents spawned with a repository; nil without one
	engrams                  AgentEngrams       // boots engrams for agents started as one; nil without
	evalEngrams              EvalEngramHomes    // the trials' engram copies (LEG-922); nil refuses a trial's engram
	cloneHooksMu             sync.Mutex
	cloneHooks               *CloneHooks // the operator's clone hooks, run on a fresh clone; nil without
	setupsMu                 sync.Mutex
	setups                   map[string]string // task -> the status file of its clone's setup, while it runs
	sandbox                  *SandboxSettings  // nil: agents run unsandboxed
	scratch                  SandboxScratch    // the sandboxes' scratch folders, removed when executions end
	store                    *store.Store
	tmux                     TmuxManager
	workDir                  string
	adapter                  AIToolAdapter
	adapters                 map[string]AIToolAdapter // optional registry keyed by name; falls back to `adapter`
	socketPath               string
	tmuxOptions              map[string]string
	prSvc                    PRTrackingService
	checkoutInspector        CheckoutInspector
	guidance                 RepositoryGuidanceSource
	knowledgeGuidance        func(context.Context) string
	prModes                  PullRequestModeSource
	reeveName                ReeveNameSource
	repoResources            RepositoryResourceSource
	docker                   *SandboxDocker
	reviewsOff               bool
	briefDefault             bool
	hasSkill                 func(name string) bool
	binaryPath               string
	bus                      EventPublisher
	workStages               *WorkStageService
	briefKickoffDelay        time.Duration
	notifier                 Notifier
	osNotifier               Notifier
	learning                 LearningPromptProvider
	learningMaxItems         int
	learningMaxBytes         int
	peerAwareness            bool
	peerMessageSent          func()
	reeveWakes               bool
	// nativeBindTimeout bounds how long a launch message waits for the
	// session's native endpoint before it is typed into the pane instead.
	nativeBindTimeout time.Duration
	chimeraModWait    time.Duration
	// launchOwner names this service as the deliverer of the launch
	// messages it keeps in launch_messages (launch_messages.go).
	launchOwner      string
	launchBeat       launchBeat
	launchDeliveries sync.Map
	// launchWG counts the deliveries running in the background, so tests
	// can wait for them before closing the store (waitLaunchDeliveries).
	launchWG         sync.WaitGroup
	foregroundAgents sync.Map

	sendKeysAdapter AgentInteraction
	chimeraAdapter  *ChimeraInteractionAdapter

	conflictsMu   sync.Mutex
	lastConflicts []AgentSpawnConflict

	modelCacheMu         sync.Mutex
	modelCacheRefreshing map[string]bool
	modelCacheNow        func() time.Time
	modelCacheTTL        time.Duration
}

// LastSpawnConflicts returns a copy of the scope-overlap warnings collected
// during the most recent SpawnAgent call. Callers (e.g. SwarmService) use this
// to surface advisory warnings to the conductor. Returns a defensive copy so
// concurrent SpawnAgent calls cannot mutate the slice mid-iteration.
func (a *agentService) LastSpawnConflicts() []AgentSpawnConflict {
	a.conflictsMu.Lock()
	defer a.conflictsMu.Unlock()
	if len(a.lastConflicts) == 0 {
		return nil
	}
	out := make([]AgentSpawnConflict, len(a.lastConflicts))
	copy(out, a.lastConflicts)
	return out
}

func (a *agentService) setLastConflicts(c []AgentSpawnConflict) {
	a.conflictsMu.Lock()
	defer a.conflictsMu.Unlock()
	a.lastConflicts = c
}

// Tmux returns the underlying TmuxManager. Used by SwarmService for direct
// send-keys delivery to swarm participants.
func (a *agentService) Tmux() TmuxManager {
	return a.tmux
}

// briefKickoffDelay is the default pause between the launch command and the
// "read your brief" send-keys. Override per-process via
// AgentServiceOptions.BriefKickoffDelay (wired from cfg.Swarm.BriefKickoffDelayMs).
// 250ms covers claude/chimera boot in practice on local hardware.
const briefKickoffDelay = 250 * time.Millisecond

// nativeBindTimeout is how long a launch message waits for a session that is
// expected to bind a native endpoint. It covers the tool's boot; a session
// that has not bound by then gets the message typed, as before.
const nativeBindTimeout = 30 * time.Second

// nativeBindPoll is how often a waiting launch message checks for the binding.
const nativeBindPoll = 50 * time.Millisecond

// briefKickoffMessage is the short instruction send-keysed to a swarm agent
// after auto-launch. It is intentionally terse and directive: read the brief
// file, then begin. The role prompt (worker.md / conductor.md) reinforces the
// contract that the brief file is authoritative.
const briefKickoffMessage = `Read $LEGATO_BRIEF_FILE in full — that file is your complete assignment. Then begin work as instructed.`

// writeAgentPromptFiles writes the role system prompt and per-worker brief
// to per-agent files under ~/.legato/agents/<taskID>/. Returns the
// canonical paths (empty strings when content is empty), or a non-nil error
// when the filesystem cannot be written. Files are 0600 to keep prompts off
// other users on shared machines.
func writeAgentPromptFiles(taskID, rolePrompt, brief string) (string, string, error) {
	if taskID == "" {
		return "", "", fmt.Errorf("taskID is required")
	}
	dir, err := swarm.AgentDir(taskID)
	if err != nil {
		return "", "", fmt.Errorf("resolve agent dir: %w", err)
	}
	rolePath := ""
	if rolePrompt != "" {
		rolePath = filepath.Join(dir, "role-prompt.md")
		if err := os.WriteFile(rolePath, []byte(rolePrompt), 0o600); err != nil {
			return "", "", fmt.Errorf("write role prompt: %w", err)
		}
	}
	briefPath := ""
	if brief != "" {
		briefPath = filepath.Join(dir, "brief.md")
		if err := os.WriteFile(briefPath, []byte(brief), 0o600); err != nil {
			return "", "", fmt.Errorf("write brief: %w", err)
		}
	}
	return rolePath, briefPath, nil
}

// rolePromptForAdapter resolves the role system prompt for a swarm
// participant, prepending any adapter preamble. Returns empty when there is
// no role — plain (non-swarm) spawns use generalPromptForAdapter instead, so
// the swarm-specific preamble never reaches an ephemeral agent.
func rolePromptForAdapter(adapter AIToolAdapter, role string) string {
	if adapter == nil || role == "" {
		return ""
	}
	rolePrompt := ""
	if rp, ok := adapter.(RolePromptingAdapter); ok {
		rolePrompt = rp.RoleSystemPrompt(role)
	}
	if pp, ok := adapter.(RolePromptPreambleAdapter); ok {
		if preamble := pp.RolePromptPreamble(); preamble != "" {
			if rolePrompt != "" {
				rolePrompt = preamble + "\n\n---\n\n" + rolePrompt
			} else {
				rolePrompt = preamble
			}
		}
	}
	return rolePrompt
}

// generalPromptForAdapter returns a standalone prompt for a plain (non-swarm)
// agent spawn. Adapters opt in via GeneralPromptAdapter; the prompt is used as
// the initial user turn for tools whose launch is self-kickoff (e.g. Chimera's
// --prompt). Returns empty when the adapter doesn't supply one, in which case
// the session launches with no injected first message.
func generalPromptForAdapter(adapter AIToolAdapter) string {
	if adapter == nil {
		return ""
	}
	if gp, ok := adapter.(GeneralPromptAdapter); ok {
		return gp.GeneralPrompt()
	}
	return ""
}

func joinPromptSections(parts ...string) string {
	nonempty := make([]string, 0, len(parts))
	for _, part := range parts {
		if strings.TrimSpace(part) != "" {
			nonempty = append(nonempty, part)
		}
	}
	return strings.Join(nonempty, "\n\n---\n\n")
}

// EventPublisher publishes events. Wraps *events.Bus to keep the service layer
// loosely coupled.
type EventPublisher interface {
	PublishAgentStarted(taskID string)
	PublishAgentDied(taskID, parentTaskID, subtaskID, role string)
	// PublishSlotAgentDied announces that a named slot's agent ended, which
	// is not the task's agent ending.
	PublishSlotAgentDied(taskID, slot string)
	PublishAgentActivityChanged(taskID, activity string)
	PublishAgentChimeraDiscovered(taskID string)
	PublishWorkflowChanged(runID string)
}

// NewWorkDefaults selects the agent and optional tier for fresh, unspecified work.
type NewWorkDefaults struct {
	Agent   string
	Tier    string
	Account string
	// Profile is the usage profile they come from, "" for none.
	Profile string
}

// AccountFor is the account new work with the agent tool kind takes when
// it names no account: the profile's, when kind is the profile's own tool,
// else none (LEG-715). Naming the tool does not drop the account; only an
// explicit account, "default" included, does.
func (d NewWorkDefaults) AccountFor(kind string) string {
	if kind != "" && kind == d.Agent {
		return d.Account
	}
	return ""
}

// AgentServiceOptions configures optional AI tool integration for agent sessions.
type AgentServiceOptions struct {
	// ClaudeManagedSettingsDir is the platform's OS-level policy directory.
	// Tests supply only synthetic settings; the command entry point wires it.
	ClaudeManagedSettingsDir string
	ClaudeAccounts           []config.ClaudeAccount
	AccountDataDir           string
	// NewWorkDefaults selects fresh work with no explicit agent, for the
	// repository (host/owner/name, "" for none) the spawn works in. Nil
	// uses Adapter; callback failures refuse the spawn before launch
	// validation.
	NewWorkDefaults func(ctx context.Context, repo string) (NewWorkDefaults, error)
	// UsageProfile reads the usage profile of that name, whether or not it
	// is active: what a spawn naming one (AgentSpawnOptions.UsageProfile)
	// takes. An error, an unknown name included, refuses the spawn.
	UsageProfile func(ctx context.Context, name string) (NewWorkDefaults, error)
	// NewWorkInspector reads the repository of a working directory a spawn
	// names, for its usage defaults only (CheckoutInspector when nil). It
	// does not turn on code-context capture, which CheckoutInspector does.
	NewWorkInspector CheckoutInspector
	// ToolCheck, when set, is asked before a spawn whether the chosen
	// agent tool (its adapter name) can start; an error refuses the spawn
	// before anything is made. Doctor.SpawnCheck is the runtime's.
	ToolCheck func(ctx context.Context, tool string) error
	// ToolVersion, when set, is the version of an agent tool (its adapter
	// name) as Legato last read it, "" when it cannot tell; each new
	// execution records it. Doctor.ToolVersion is the runtime's.
	ToolVersion func(ctx context.Context, tool string) string
	// Adapter is the default AI tool adapter used when AgentSpawnOptions
	// doesn't specify an AgentKind, or when the requested AgentKind isn't
	// in the Adapters registry.
	Adapter AIToolAdapter
	// Adapters is the per-name registry consulted when AgentSpawnOptions.AgentKind
	// is non-empty. Lets a single agent service support multiple AI tools
	// (e.g. one swarm using Chimera workers + Claude reviewers).
	Adapters               map[string]AIToolAdapter
	SocketPath             string
	TmuxOptions            map[string]string
	PRService              PRTrackingService
	CheckoutInspector      CheckoutInspector
	BinaryPath             string // Absolute path to legato binary for tmux status line
	EventBus               EventPublisher
	BriefKickoffDelay      time.Duration // override the default brief-kickoff send-keys delay
	Notifier               Notifier
	OSNotifier             Notifier // OS-native desktop notifications (Linux/macOS)
	LearningPromptProvider LearningPromptProvider
	LearningPromptMaxItems int
	LearningPromptMaxBytes int
	// DisablePeerAwareness suppresses automatic startup notices. Explicit peer
	// discovery and messaging remain available.
	DisablePeerAwareness bool
	// PeerMessageSent, when set, is called after a peer message between
	// two agents is delivered and recorded, so the web UI's graph of agents
	// draws the link (the runtime tells every Legato process over IPC).
	PeerMessageSent func()
	// ReeveWakes is reeve.watch.wake: an agent's message to the Reeve
	// starts one when none runs, so a wait on the Reeve with no session is
	// still open, not unanswered.
	ReeveWakes bool
	// RepositoryGuidance adds the guidance of the repository an agent works
	// in to its launch prompt. Nil: none.
	RepositoryGuidance RepositoryGuidanceSource
	// KnowledgeGuidance is what an agent is told of the knowledge base in
	// its launch prompt, "" for nothing (no knowledge base is configured).
	// It is read at each spawn, and reaches only a spawn that is not blind
	// whose adapter is a KnowledgePromptAdapter that says so (LEG-841).
	// Nil: none.
	KnowledgeGuidance func(context.Context) string
	// PullRequestModes says, in the launch prompt of an agent that works in
	// a repository, whether it opens pull requests as drafts or ready for
	// review. Nil: nothing is said.
	PullRequestModes PullRequestModeSource
	// ReeveName names the Reeve's agent in ListAgents.
	ReeveName ReeveNameSource
	// RepositoryResources gives every agent working in a repository its
	// resources, as if ticked at spawn. Nil: none.
	RepositoryResources RepositoryResourceSource
	// ReviewsOff tells agents to skip Legato's review tours and handoff
	// packets unless the person asks for one.
	ReviewsOff bool
	// BriefDefault is review_passes.brief: a workflow run's agents are told
	// to capture a tour but not to write a review handoff packet, since the
	// review brief replaces it.
	BriefDefault bool
	// HasSkill says whether agents have a skill of that name (managed or
	// the agent tools' own): the reviews prompt names legato-review only
	// then. Nil: assume they do.
	HasSkill func(name string) bool
	// Sandbox runs agents in Legato's sandbox. Nil: no sandbox.
	Sandbox *SandboxSettings
	// SandboxScratch is where sandboxes keep their scratch, removed when
	// their executions end and swept on reconcile, also while the sandbox
	// is off. Nil: the Sandbox's own.
	SandboxScratch *SandboxScratch
	// Capabilities chooses what each agent is given beyond its tool: the
	// skills that are on. Nil: nothing. See agent_capabilities.go.
	Capabilities CapabilitySource
	// ManagedHooks decides which managed hooks each agent is given and
	// why each other is off, recorded per execution. Nil: none, and nothing
	// recorded. See managed_hook_policy.go.
	ManagedHooks HookSource
	// CapabilityFolders is where each execution's capabilities are copied,
	// removed when it ends and swept on reconcile.
	CapabilityFolders CapabilityFolders
}

// JobCloner makes the clone an agent spawned with a repository works in.
type JobCloner interface {
	JobClone(ctx context.Context, req JobCloneRequest) (store.JobClone, error)
}

// SetRepositories lets agents spawned from now on work in a clone of a
// repository.
// SetWorkStages gives the service the process's agent stages, which a spawn
// that does not resume resets. Without it the service resets through stages
// of its own over its store, which publish nothing.
func (a *agentService) SetWorkStages(stages *WorkStageService) {
	a.workStages = stages
}

func (a *agentService) SetRepositories(repos JobCloner) {
	a.sessionEnvMu.Lock()
	defer a.sessionEnvMu.Unlock()
	a.repos = repos
}

// AgentEngrams boots an engram for a spawn and ends its session
// (EngramService).
type AgentEngrams interface {
	Boot(ctx context.Context, req EngramBootRequest) (EngramBoot, error)
	EndSession(ctx context.Context, ref EngramSessionRef) error
	// Touch records that an engram was spawned in dir, for the order of
	// its place's bound engrams.
	Touch(ctx context.Context, dir, name string) error
}

// SetEngrams lets agents spawned from now on start as engrams.
func (a *agentService) SetEngrams(engrams AgentEngrams) {
	a.sessionEnvMu.Lock()
	defer a.sessionEnvMu.Unlock()
	a.engrams = engrams
}

func (a *agentService) engramBooter() AgentEngrams {
	a.sessionEnvMu.Lock()
	defer a.sessionEnvMu.Unlock()
	return a.engrams
}

// SetEvalEngrams lets a trial's agent boot its engram, in its trial's copy
// (LEG-922). Without it a trial's agent that names an engram is refused.
func (a *agentService) SetEvalEngrams(homes EvalEngramHomes) {
	a.sessionEnvMu.Lock()
	defer a.sessionEnvMu.Unlock()
	a.evalEngrams = homes
}

func (a *agentService) evalEngramHomes() EvalEngramHomes {
	a.sessionEnvMu.Lock()
	defer a.sessionEnvMu.Unlock()
	return a.evalEngrams
}

func (a *agentService) repositories() JobCloner {
	a.sessionEnvMu.Lock()
	defer a.sessionEnvMu.Unlock()
	return a.repos
}

// SetSessionEnv gives every session spawned from now on the environment of
// the credential channels.
func (a *agentService) SetSessionEnv(provider SessionEnvProvider) {
	a.sessionEnvMu.Lock()
	defer a.sessionEnvMu.Unlock()
	a.sessionEnv = provider
}

// SetBrokerEnv gives every session spawned from now on the host broker's
// socket and a token of its own.
func (a *agentService) SetBrokerEnv(provider SessionEnvProvider) {
	a.sessionEnvMu.Lock()
	defer a.sessionEnvMu.Unlock()
	a.brokerEnv = provider
}

func (a *agentService) brokerSessionEnv() SessionEnvProvider {
	a.sessionEnvMu.Lock()
	defer a.sessionEnvMu.Unlock()
	return a.brokerEnv
}

func (a *agentService) credentialEnv() SessionEnvProvider {
	a.sessionEnvMu.Lock()
	defer a.sessionEnvMu.Unlock()
	return a.sessionEnv
}

// NewAgentService creates an AgentService.
func NewAgentService(s *store.Store, tmux TmuxManager, workDir string, opts ...AgentServiceOptions) AgentService {
	svc := &agentService{store: s, tmux: tmux, workDir: workDir, briefKickoffDelay: briefKickoffDelay, peerAwareness: true, nativeBindTimeout: nativeBindTimeout, chimeraModWait: 10 * time.Second, launchOwner: newLaunchOwner()}
	// Every spawn resets its place's stage, whichever process spawns; the
	// runtime gives its shared stages, which also announce the change.
	svc.workStages = NewWorkStageService(s, nil)
	if len(opts) > 0 {
		svc.adapter = opts[0].Adapter
		svc.newWorkDefaults = opts[0].NewWorkDefaults
		svc.usageProfile = opts[0].UsageProfile
		svc.newWorkInspector = opts[0].NewWorkInspector
		svc.claudeAccounts = slices.Clone(opts[0].ClaudeAccounts)
		svc.claudeManagedSettingsDir = opts[0].ClaudeManagedSettingsDir
		svc.accountDataDir = opts[0].AccountDataDir
		svc.adapters = opts[0].Adapters
		svc.socketPath = opts[0].SocketPath
		svc.tmuxOptions = opts[0].TmuxOptions
		svc.prSvc = opts[0].PRService
		svc.checkoutInspector = opts[0].CheckoutInspector
		svc.guidance = opts[0].RepositoryGuidance
		svc.knowledgeGuidance = opts[0].KnowledgeGuidance
		svc.prModes = opts[0].PullRequestModes
		svc.reeveName = opts[0].ReeveName
		svc.repoResources = opts[0].RepositoryResources
		if opts[0].Sandbox != nil {
			svc.docker = opts[0].Sandbox.Docker
		}
		svc.reviewsOff = opts[0].ReviewsOff
		svc.briefDefault = opts[0].BriefDefault
		svc.hasSkill = opts[0].HasSkill
		svc.binaryPath = opts[0].BinaryPath
		svc.bus = opts[0].EventBus
		if opts[0].BriefKickoffDelay > 0 {
			svc.briefKickoffDelay = opts[0].BriefKickoffDelay
		}
		svc.notifier = opts[0].Notifier
		svc.toolCheck = opts[0].ToolCheck
		svc.toolVersion = opts[0].ToolVersion
		svc.osNotifier = opts[0].OSNotifier
		svc.learning = opts[0].LearningPromptProvider
		svc.learningMaxItems = opts[0].LearningPromptMaxItems
		svc.learningMaxBytes = opts[0].LearningPromptMaxBytes
		svc.peerAwareness = !opts[0].DisablePeerAwareness
		svc.peerMessageSent = opts[0].PeerMessageSent
		svc.reeveWakes = opts[0].ReeveWakes
		svc.sandbox = opts[0].Sandbox
		svc.capabilities = opts[0].Capabilities
		svc.managedHooks = opts[0].ManagedHooks
		svc.capabilityFolders = opts[0].CapabilityFolders
		switch {
		case opts[0].SandboxScratch != nil:
			svc.scratch = *opts[0].SandboxScratch
		case opts[0].Sandbox != nil:
			svc.scratch = scratchFor(opts[0].Sandbox.Base)
		}
	}
	// Wire the interaction adapters. The send-keys adapter is always
	// available (it wraps the tmux manager). The Chimera adapter is only
	// used for agents with a discovered endpoint.
	svc.sendKeysAdapter = NewSendKeysAdapter(tmux, s, svc.verifyPaneDelivery)
	if guarded, ok := tmux.(interface {
		SetDeliveryGuard(func(string, string) error)
	}); ok {
		guarded.SetDeliveryGuard(svc.verifyPaneCommand)
	}
	if guarded, ok := tmux.(interface {
		SetAnswerGuard(func(string, string) error)
	}); ok {
		guarded.SetAnswerGuard(svc.verifyPromptAnswer)
	}
	// A sandboxed agent's pane has bwrap in front, not the tool: the guards
	// are told what bwrap runs (LEG-874).
	if wrapped, ok := tmux.(interface{ SetForegroundWrappers(...string) }); ok {
		wrapped.SetForegroundWrappers(sandbox.Bwrap{}.Name())
	}
	svc.chimeraAdapter = NewChimeraInteractionAdapter(s, nil)
	return svc
}

// samePath says whether two paths name the same folder, links resolved.
func samePath(a, b string) bool {
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return ra == rb
}

func peerCoordinationContext(peers []AgentPeer) string {
	peerIDs := make([]string, 0, len(peers))
	for _, peer := range peers {
		peerIDs = append(peerIDs, fmt.Sprintf("%s (%s)", peer.TaskID, peer.ExecutionID))
	}
	return fmt.Sprintf("## Active worktree peers\n\nAgents already working in this Git worktree: %s. Before reverting unexpected changes, use `legato agent message <task-id> <text>` to coordinate.", strings.Join(peerIDs, ", "))
}

func (a *agentService) notifyPeerJoin(taskID, executionID, workDir string, adapter AIToolAdapter, peers []AgentPeer, notifyNewcomer bool) {
	root, err := gitWorktreeRoot(workDir)
	if err != nil {
		root = workDir
	}
	if notifyNewcomer {
		// The newcomer is told once it can take a message; its peers hear of
		// it after that, as they always did.
		a.awaitNativeEndpoint(context.Background(), taskID, adapter)
		if err := a.QueueMessage(context.Background(), taskID, "[legato coordination] "+strings.TrimPrefix(peerCoordinationContext(peers), "## Active worktree peers\n\n")); err != nil {
			log.Printf("agent coordination notice to %s (%s) failed: %v", taskID, executionID, err)
		}
	}
	// Legato's own notice, not the newcomer's words: it goes out without the
	// peer framing and names the command that reaches the newcomer itself.
	notice := fmt.Sprintf("[legato coordination] Agent %s (%s) joined Git worktree %s. It may create shared-tree changes; use `legato agent message %s <text>` before reverting unexpected edits.", taskID, executionID, root, taskID)
	for _, peer := range peers {
		if err := a.QueueMessage(context.Background(), peer.TaskID, notice); err != nil {
			log.Printf("agent coordination join notice from %s to %s failed: %v", taskID, peer.TaskID, err)
		}
	}
}

// deliverLaunchMessages keeps each message until its transport accepts it.
// Chimera launch tasks require a new native turn; only other terminal agents
// use the prompt-file pointer fallback.
func (a *agentService) deliverLaunchMessages(ctx context.Context, executionID, taskID, session string, adapter AIToolAdapter, messages []store.LaunchMessage, promptFile string) {
	if _, active := a.launchDeliveries.LoadOrStore(executionID, struct{}{}); active {
		log.Printf("launch messages for %s (%s) skipped: delivery already in progress", taskID, executionID)
		return
	}
	defer a.launchDeliveries.Delete(executionID)

	// The agent tool starts once its clone is set up, which takes minutes
	// the first time the dependencies are fetched.
	// codeeval-ignore lost-errors/log-and-continue: it fails only on its timeout or an ended ctx: the messages go anyway, as the tool starts after the setup, and a setup still running shows in the pane
	if err := a.AwaitCloneSetup(ctx, taskID); err != nil {
		log.Printf("launch messages for %s: %v", session, err)
	}
	native := a.awaitNativeEndpoint(ctx, taskID, adapter)
	if !native && a.failUnboundWorkflowSteps(ctx, executionID, taskID, session, adapter) {
		return
	}
	for _, kept := range messages {
		owned, err := a.store.OwnsLaunchMessage(ctx, executionID, kept.Position, a.launchOwner)
		if err != nil {
			log.Printf("launch message %s/%d for %s retained: checking ownership: %v", executionID, kept.Position, taskID, err)
			return
		}
		if !owned {
			log.Printf("launch message %s/%d for %s skipped: no longer pending for this owner", executionID, kept.Position, taskID)
			return
		}
		message := kept.Message
		if adapter != nil && adapter.Name() == "chimera" {
			if !native {
				err = fmt.Errorf("native binding not ready; launch message was not typed into the composer")
			} else {
				deliveryCtx, cancel := context.WithTimeout(ctx, a.nativeBindTimeout)
				err = a.chimeraAdapter.startLaunchMessage(deliveryCtx, taskID, message)
				cancel()
			}
		} else if native {
			err = a.QueueMessage(ctx, taskID, message)
		} else {
			err = a.verifyPaneDelivery(session)
			if err == nil {
				typed := message
				if promptFile != "" && strings.ContainsAny(message, "\n\r\"") {
					typed = "Read " + promptFile + " in full: it is your task from the operator. Then do it."
				}
				err = a.tmux.SendKeysLine(session, typed)
			}
		}
		if err != nil {
			log.Printf("launch message %s/%d for %s retained: delivery failed: %v", executionID, kept.Position, taskID, err)
			return
		}
		completed, err := a.store.CompleteLaunchMessage(ctx, executionID, kept.Position, a.launchOwner)
		if err != nil {
			log.Printf("launch message %s/%d for %s accepted but acknowledgement failed; retained message may replay: %v", executionID, kept.Position, taskID, err)
			return
		}
		if !completed {
			log.Printf("launch message %s/%d for %s accepted but ownership changed before acknowledgement", executionID, kept.Position, taskID)
			return
		}
		log.Printf("launch message %s/%d for %s delivered (native: %t)", executionID, kept.Position, taskID, native)
	}
}

// failUnboundWorkflowSteps fails the workflow steps waiting on an agent whose
// native route never came up, instead of holding its prompt for a delivery
// that will not happen while the step waits forever (LEG-531). The prompt is
// dropped with the step: delivered later, it would start work for a step
// that has already failed. It reports whether it failed any step; an agent
// no step waits on keeps its prompt as before.
func (a *agentService) failUnboundWorkflowSteps(ctx context.Context, executionID, taskID, tmuxSession string, adapter AIToolAdapter) bool {
	binder, ok := adapter.(NativeBindingAdapter)
	if !ok || !binder.BindsNativeEndpoint() {
		return false
	}
	session, err := slotSession(ctx, a.store, taskID)
	if err != nil || session.ExecutionID != executionID {
		return false
	}
	attempts, err := a.store.ListWaitingWorkflowAttemptsByAgentSession(ctx, session.ID)
	if err != nil || len(attempts) == 0 {
		return false
	}
	reason := fmt.Sprintf("the agent never connected to Legato: its %s session did not bind its native route within %s, so its prompt was not delivered (its terminal is tmux session %s)",
		adapter.Name(), a.nativeBindTimeout, tmuxSession)
	failed := false
	for _, attempt := range attempts {
		if err := a.store.FailWorkflowStep(ctx, attempt.RunID, attempt.Path, attempt.ID, reason); err != nil {
			if !errors.Is(err, store.ErrWorkflowStateConflict) {
				log.Printf("failing workflow step run=%s step=%s of unbound agent %s: %v", attempt.RunID, attempt.Path, taskID, err)
			}
			continue
		}
		failed = true
		log.Printf("workflow step failed run=%s step=%s attempt=%s: %s", attempt.RunID, attempt.Path, attempt.ID, reason)
		if a.bus != nil {
			a.bus.PublishWorkflowChanged(attempt.RunID)
		}
	}
	if failed {
		if err := a.store.DeleteLaunchMessages(ctx, executionID); err != nil {
			log.Printf("dropping launch messages of %s (%s): %v", taskID, executionID, err)
		}
	}
	return failed
}

// awaitNativeEndpoint waits for adapters that bind natively; other tools get
// the fixed kickoff delay. False leaves the caller to choose its failure path.
func (a *agentService) awaitNativeEndpoint(ctx context.Context, taskID string, adapter AIToolAdapter) bool {
	binder, ok := adapter.(NativeBindingAdapter)
	if !ok || !binder.BindsNativeEndpoint() {
		time.Sleep(a.briefKickoffDelay)
		return false
	}
	deadline := time.Now().Add(a.nativeBindTimeout)
	for {
		session, err := slotSession(ctx, a.store, taskID)
		if err != nil {
			return false
		}
		if session.ChimeraEndpoint != nil && session.ChimeraSessionID != nil {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(nativeBindPoll)
	}
}

func (a *agentService) rememberAgentWorkingDir(ctx context.Context, taskID, workDir string) error {
	task, err := a.store.GetTask(ctx, taskID)
	if err != nil {
		return err
	}
	codeContext, err := store.ParseCodeContext(task.CodeContext)
	if err != nil {
		return fmt.Errorf("parsing task code context: %w", err)
	}
	if codeContext == nil {
		codeContext = &store.CodeContext{}
	}
	codeContext.WorkingDir = workDir
	codeContext.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	return a.store.SetCodeContext(ctx, taskID, codeContext)
}

func (a *agentService) captureAgentCodeContext(taskID, workDir string) {
	captured, err := a.checkoutInspector.InspectCodeContext(workDir)
	if err != nil || captured == nil || isDefaultBranch(captured.Branch, captured.BaseBranch) {
		return
	}
	ctx := context.Background()
	task, err := a.store.GetTask(ctx, taskID)
	if err != nil {
		return
	}
	existing, _ := store.ParseCodeContext(task.CodeContext)
	if existing != nil && (existing.RepoSource == "manual" || existing.BranchSource == "manual" || existing.RepoSource == "worktree") {
		return
	}
	captured.WorkingDir = workDir
	captured.RepoSource = "agent"
	captured.BranchSource = "agent"
	captured.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if err := a.store.SetCodeContext(ctx, taskID, captured); err != nil {
		return
	}
	// The same checkout on the same branch (a resume, a reload) keeps what
	// was found: only branches with no pull request are looked for. A new
	// branch looks again from nothing.
	if existing != nil && existing.Repo == captured.Repo && existing.Branch == captured.Branch {
		if actions, ok := a.prSvc.(PRBranchActions); ok {
			_ = actions.DiscoverPRs(ctx, taskID)
		}
		return
	}
	if actions, ok := a.prSvc.(PRTaskActions); ok {
		_ = actions.RediscoverPR(ctx, taskID)
	}
}

// resolveAdapter returns the adapter to use for the given kind, falling back
// to the default adapter when kind is empty or unknown.
// The special kind "shell" returns nil so the tmux session stays at a
// plain shell prompt with no auto-launch.
func (a *agentService) resolveAdapter(kind string) AIToolAdapter {
	if kind == "shell" {
		return nil
	}
	if kind != "" && a.adapters != nil {
		if found, ok := a.adapters[kind]; ok {
			return found
		}
	}
	return a.adapter
}

// AdapterFor returns the AIToolAdapter for the given kind. Empty kind
// resolves to the default adapter. "shell" returns nil. Delegates to
// resolveAdapter so that callers (e.g. SwarmService) can look up adapters
// dynamically without importing the adapter resolution logic.
func (a *agentService) AdapterFor(kind string) AIToolAdapter {
	return a.resolveAdapter(kind)
}

// collectSiblingConflicts walks active swarm siblings and returns scope
// overlaps. "Active" is `dispatched`, `in_progress`, or `reporting` — any
// state where the worker still owns its scope.
func (a *agentService) collectSiblingConflicts(ctx context.Context, opt AgentSpawnOptions, workDir string) ([]AgentSpawnConflict, error) {
	var out []AgentSpawnConflict
	for _, status := range []string{"dispatched", "in_progress", "reporting"} {
		siblings, err := a.store.ListSubtasksByParentAndStatus(ctx, opt.ParentTaskID, status)
		if err != nil {
			return nil, err
		}
		for _, sib := range siblings {
			if sib.ID == opt.SubtaskID {
				continue
			}
			sibScope, _ := store.ParseScopeGlobs(sib.ScopeGlobs)
			hit, files := swarm.ScopeOverlaps(opt.Scope, sibScope, workDir)
			if hit {
				out = append(out, AgentSpawnConflict{
					SiblingSubtaskID: sib.ID,
					SiblingTitle:     sib.Title,
					Files:            files,
				})
			}
		}
	}
	return out, nil
}

func (a *agentService) SpawnWorkflowAgent(ctx context.Context, taskID string, opt AgentSpawnOptions) (*store.AgentSession, error) {
	if err := a.SpawnAgent(ctx, taskID, 0, 0, opt); err != nil {
		return nil, err
	}
	return a.store.GetAgentSessionByTaskID(ctx, taskID)
}

func (a *agentService) SpawnEphemeralAgent(ctx context.Context, title string, width, height int, opts ...AgentSpawnOptions) error {
	var opt AgentSpawnOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	opt.Ephemeral = true
	if err := a.ValidateLaunchModel(ctx, "", opt); err != nil {
		return err
	}
	taskID, err := a.CreateEphemeralTask(ctx, title)
	if err != nil {
		return err
	}
	if report := spawnReportFrom(ctx); report != nil {
		report.TaskID = taskID
	}
	return a.SpawnAgent(ctx, taskID, width, height, opt)
}

// CreateEphemeralTask makes the task of an agent that belongs to no card,
// before the agent is started: a spawn that clones in the background
// answers with it at once.
func (a *agentService) CreateEphemeralTask(ctx context.Context, title string) (string, error) {
	taskID, err := a.store.CreateEphemeralTask(ctx, title)
	if err != nil {
		return "", fmt.Errorf("creating ephemeral task: %w", err)
	}
	return taskID, nil
}

// RegisteredAdapters returns the names of all registered adapters sorted
// alphabetically.
func (a *agentService) RegisteredAdapters() []string {
	if a.adapters == nil {
		return nil
	}
	names := make([]string, 0, len(a.adapters))
	for name := range a.adapters {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// DefaultAdapter reads the new-work default with a background context. On
// failure it shows the configured default; SpawnAgent returns the error.
func (a *agentService) DefaultAdapter() string {
	defaults, err := a.NewWorkDefaults(context.Background(), "")
	if err == nil {
		return defaults.Agent
	}
	return a.baseDefaultAdapter()
}

// keepProfileAccount gives new work that names an agent tool and no
// account the usage profile's account, when the profile's tool is the one
// named (NewWorkDefaults.AccountFor). A resume keeps its saved account, and
// the work the profile never chooses for here (swarm roles; the Reeve,
// which resolves its own profile in ReeveService) is left as the caller
// made it.
func (a *agentService) keepProfileAccount(ctx context.Context, taskID string, opt *AgentSpawnOptions) (profile string, err error) {
	if opt.AgentKind == "" || opt.Account != "" || opt.AccountIdentity != nil || opt.SessionPolicy == "resume" || opt.Role != "" || opt.ParentTaskID != "" || IsReeveTask(ctx, a.store, taskID) {
		return "", nil
	}
	kind := opt.AgentKind
	if adapter := a.resolveAdapter(kind); adapter != nil {
		kind = adapter.Name()
	}
	if kind != "claude-code" {
		return "", nil
	}
	defaults, err := a.NewWorkDefaultsFor(ctx, taskID, *opt)
	if err != nil {
		return "", err
	}
	opt.Account = defaults.AccountFor(kind)
	return defaults.profileOf(opt.Account), nil
}

// profileOf is the profile an account was taken from, "" when none was.
func (d NewWorkDefaults) profileOf(account string) string {
	if account == "" {
		return ""
	}
	return d.Profile
}

func (a *agentService) NewWorkDefaultsFor(ctx context.Context, taskID string, opt AgentSpawnOptions) (NewWorkDefaults, error) {
	return a.NewWorkDefaults(ctx, a.newWorkRepository(ctx, taskID, opt))
}

// newWorkRepository is the repository a spawn works in, as its launch
// context records it, in spawnProjectKey's order: the repository it
// clones, the job clone it joins, its task's code context, then the origin
// of a working directory it names. Never the agent service's own folder,
// which is a guess. "" when none is known.
func (a *agentService) newWorkRepository(ctx context.Context, taskID string, opt AgentSpawnOptions) string {
	if repo, ok := config.NormalizeRepository(opt.Repo); ok {
		return repo
	}
	if opt.Clone != 0 {
		if clone, err := a.store.JobCloneByID(ctx, opt.Clone); err == nil && clone != nil {
			if repo, ok := config.NormalizeRepository(clone.Repo); ok {
				return repo
			}
		}
	}
	if task, err := a.store.GetTask(ctx, taskID); err == nil {
		if cc, err := store.ParseCodeContext(task.CodeContext); err == nil && cc != nil {
			if repo, ok := config.NormalizeRepository(cc.Repo); ok {
				return repo
			}
		}
	}
	inspector := a.newWorkInspector
	if inspector == nil {
		inspector = a.checkoutInspector
	}
	if opt.WorkingDir != "" && !opt.WorkingDirDefaulted && inspector != nil {
		if cc, err := inspector.InspectCodeContext(opt.WorkingDir); err == nil && cc != nil {
			if repo, ok := config.NormalizeRepository(cc.Repo); ok {
				return repo
			}
		}
	}
	return ""
}

func (a *agentService) NewWorkDefaults(ctx context.Context, repo string) (NewWorkDefaults, error) {
	if a.newWorkDefaults != nil {
		defaults, err := a.newWorkDefaults(ctx, repo)
		if err != nil {
			return NewWorkDefaults{}, err
		}
		if defaults.Agent != "" {
			return defaults, nil
		}
	}
	return NewWorkDefaults{Agent: a.baseDefaultAdapter()}, nil
}

func (a *agentService) baseDefaultAdapter() string {
	if a.adapter == nil {
		return ""
	}
	return a.adapter.Name()
}

// KillAgent stops the agent of an agent ID: the task's main slot's, or a
// named slot's (<task>_<slot>).
func (a *agentService) KillAgent(ctx context.Context, taskID string) error {
	taskID, slot := SplitAgentID(taskID)
	return a.stopAgentInSlot(ctx, taskID, slot, true)
}

// stopAgent ends the agent of taskID. announce says whether the agent has
// ended for good: a restart stops it without announcing that it died.
func (a *agentService) stopAgent(ctx context.Context, taskID string, announce bool) error {
	return a.stopAgentInSlot(ctx, taskID, store.SlotMain, announce)
}

// stopAgentInSlot ends the agent of one of the task's slots.
func (a *agentService) stopAgentInSlot(ctx context.Context, taskID, slot string, announce bool) error {
	session, err := a.store.GetAgentSessionInSlot(ctx, taskID, slot)
	if err != nil {
		return a.clearStopped(ctx, taskID, slot, announce)
	}
	return a.stopSession(ctx, session, announce)
}

// clearStopped clears what a slot with no running agent kept of one.
func (a *agentService) clearStopped(ctx context.Context, taskID, slot string, announce bool) error {
	// No running session — delete dead records, and with them what
	// waited on one: a step must not wait on a session that is gone.
	if announce && !isWorkflowStop(ctx) {
		if latest, err := a.store.LatestAgentSessionInSlot(ctx, taskID, slot); err == nil && latest.Status == "dead" {
			if err := a.settleWaitingAttempts(ctx, *latest, "dead", WorkflowAgentStoppedReason); err != nil {
				return err
			}
		}
	}
	return a.store.DeleteDeadAgentSessionsInSlot(ctx, taskID, slot)
}

// stopSession stops a running agent.
func (a *agentService) stopSession(ctx context.Context, session *store.AgentSession, announce bool) error {
	taskID, slot := session.TaskID, session.Slot
	// Until the pane has stopped, its session stays running: a pane that
	// cannot be stopped keeps its execution and its sandbox's scratch.
	if err := a.tmux.Kill(session.TmuxSession); err != nil {
		return fmt.Errorf("stopping the agent's pane: %w", err)
	}

	if session.ExecutionID != "" {
		if err := a.EndExecution(ctx, session.ExecutionID, store.ExecutionCancelled); err != nil {
			return err
		}
	}

	if err := a.store.UpdateAgentSessionStatusInSlot(ctx, taskID, slot, "dead"); err != nil {
		return err
	}
	// The operator's stop ends what waited on the agent (LEG-689): a step
	// left waiting on a deleted session could be neither retried nor
	// reminded. A workflow's own stops (a cancel, a fail, a finish) end
	// their steps themselves, and a restart rebinds them.
	if announce && !isWorkflowStop(ctx) {
		if err := a.settleWaitingAttempts(ctx, *session, "dead", WorkflowAgentStoppedReason); err != nil {
			return err
		}
	}
	if a.bus != nil && announce && IsNamedSlot(slot) {
		a.bus.PublishSlotAgentDied(taskID, slot)
		return a.store.DeleteDeadAgentSessionsInSlot(ctx, taskID, slot)
	}
	// Publish AgentDied so the swarm conductor (and any other subscribers)
	// receive the same notification regardless of whether the kill came from
	// an explicit user/conductor action or external session termination.
	if a.bus != nil && announce {
		parent := ""
		if session.ParentTaskID != nil {
			parent = *session.ParentTaskID
		}
		subtask := ""
		if session.SubtaskID != nil {
			subtask = *session.SubtaskID
		}
		a.bus.PublishAgentDied(taskID, parent, subtask, session.Role)
	}
	return a.store.DeleteDeadAgentSessionsInSlot(ctx, taskID, slot)
}

func (a *agentService) ListAgents(ctx context.Context) ([]AgentSession, error) {
	sessions, err := a.store.ListAgentSessions(ctx)
	if err != nil {
		return nil, err
	}
	sessions = withoutShadowReviewers(sessions)

	// Query live pane commands; fall back to DB values on error.
	liveCmds, _ := a.tmux.PaneCommands()

	result := make([]AgentSession, len(sessions))
	// Read once, when an agent waits on the Reeve.
	reeveReachable := sync.OnceValue(func() bool { return reeveReachableIn(ctx, a.store, a.reeveWakes) })
	// The eval marks, read once for the list; unread, no agent is tagged.
	evalMarks, _ := ReadEvalMarks(ctx, a.store)
	for i, s := range sessions {
		startedAt, err := time.Parse("2006-01-02 15:04:05", s.StartedAt)
		if err != nil {
			startedAt = time.Now() // fallback to avoid huge elapsed times
		}
		var endedAt *time.Time
		if s.EndedAt != nil {
			t, _ := time.Parse("2006-01-02 15:04:05", *s.EndedAt)
			endedAt = &t
		}

		command := s.Command
		if liveCmd, ok := liveCmds[s.TmuxSession]; ok && liveCmd != "" {
			command = liveCmd
		}

		// Look up task presentation fields from store.
		var title, group string
		if task, err := a.store.GetTask(ctx, s.TaskID); err == nil {
			title = task.Title
			if task.Group != nil {
				group = *task.Group
			}
		}
		if s.ExecutionLabel != "" {
			title = s.ExecutionLabel // an agent.run step's name for its agent
		}

		parentID := ""
		if s.ParentTaskID != nil {
			parentID = *s.ParentTaskID
		}
		subtaskID := ""
		if s.SubtaskID != nil {
			subtaskID = *s.SubtaskID
		}
		notifyEnabled, _ := a.store.GetTaskNotifyEnabled(ctx, s.TaskID)

		attributionTaskID := s.AttributionTaskID
		if attributionTaskID == "" {
			attributionTaskID = s.TaskID
		}
		result[i] = AgentSession{
			ID:                s.ID,
			TaskID:            s.TaskID,
			ExecutionID:       s.ExecutionID,
			AttributionTaskID: attributionTaskID,
			ExecutionKind:     s.ExecutionKind,
			StartKind:         StartKind(s.StartKind),
			WorkflowRunID:     s.WorkflowRunID,
			WorkflowAttemptID: s.WorkflowAttemptID,
			Engram:            s.Engram,
			Title:             title,
			Group:             group,
			TmuxSession:       s.TmuxSession,
			Command:           command,
			AgentKind:         s.AgentKind,
			Account:           s.Account, AccountLabel: a.claudeAccountLabel(s.Account),
			Status:            s.Status,
			Activity:          s.Activity,
			Role:              s.Role,
			ParentTaskID:      parentID,
			SubtaskID:         subtaskID,
			DockerHostNetwork: s.DockerHostNetwork,
			StartedAt:         startedAt,
			EndedAt:           endedAt,
			NotifyEnabled:     notifyEnabled,
			Sandboxed:         s.Sandboxed,
			Slot:              s.Slot,
			CardTaskID:        s.TaskID,
			Reeve:             IsReeveTask(ctx, a.store, s.TaskID),
			Eval:              evalMarks.IsEvalExecution(s.ExecutionID) || evalMarks.IsEval(s.TaskID),
			WorkingDir:        s.WorkingDir,
			CloneID:           s.CloneID,
			CloneRepo:         s.CloneRepo,
			CloneBranch:       s.CloneBranch,
			OpenItems:         s.OpenItems,
			OpenDoneItems:     s.OpenDoneItems,
			PlanPending:       s.PlanPending,
			Stage:             s.WorkStage,
			StageReason:       s.WorkStageReason,
			StageSource:       s.WorkStageSource,
			StageSince:        parseStageTime(s.WorkStageSince),
		}
		result[i].ReeveWaitSince, result[i].ReeveWait = sessionReeveWait(s, reeveReachable, time.Now())
		if s.RunCardTaskID != "" {
			result[i].RunCard = &RunCard{TaskID: s.RunCardTaskID, Key: s.RunCardKey, Title: s.RunCardTitle}
		}
		if s.Status == "running" {
			result[i].BackgroundJobs = s.BackgroundJobs
			result[i].BackgroundShells = s.BackgroundShells
			result[i].HookGate = s.HookGate
		}
		if result[i].Reeve {
			if name := a.reeveName.Of(ctx); name != "" {
				result[i].ReeveName, result[i].Title = string(name), name.Start()
			}
		}
		if IsNamedSlot(s.Slot) {
			result[i].TaskID = AgentSlotKey(s.TaskID, s.Slot)
			result[i].Title = strings.TrimSpace(title + " · " + s.Slot)
		}

		// Hydrate subtask metadata for swarm workers.
		if subtaskID != "" {
			if st, err := a.store.GetSubtask(ctx, subtaskID); err == nil {
				globs, _ := store.ParseScopeGlobs(st.ScopeGlobs)
				result[i].Description = st.Description
				result[i].Prompt = st.Prompt
				result[i].Scope = globs
				if result[i].Title == "" {
					// A worker's task is its sub-task, which is no task row.
					result[i].Title = st.Title
				}
			}
		}
	}
	return result, nil
}

// EndExecution records that an execution has ended and removes its
// sandbox's scratch folders, which nothing reads after the agent.
func (a *agentService) EndExecution(ctx context.Context, executionID, status string) error {
	end := a.store.TerminalizeExecution
	if reason, ok := ctx.Value(runEndReasonKey{}).(string); ok {
		end = func(ctx context.Context, executionID, status string) error {
			return a.store.TerminalizeExecutionEndingRuns(ctx, executionID, status, reason)
		}
	}
	if err := end(ctx, executionID, status); err != nil {
		return err
	}
	// Asked before the scratch goes: the view is in the runtime folder.
	if a.docker != nil && a.docker.HasProxy(executionID) {
		a.docker.cleanLogged(executionID)
	}
	a.scratch.removeLogged(executionID)
	a.capabilityFolders.removeLogged(executionID)
	a.endEngramSession(ctx, executionID)
	a.endOperatorItems(ctx, executionID)
	return nil
}

type runEndReasonKey struct{}

// withRunEndReason says why the runs of the execution EndExecution ends
// ended, when its status does not: store.RunExited for an agent whose pane
// is gone, store.RunInterrupted for one a crash took.
func withRunEndReason(ctx context.Context, reason string) context.Context {
	return context.WithValue(ctx, runEndReasonKey{}, reason)
}

// RemoveSandboxScratch removes the scratch folders of an execution that has
// ended.
func (a *agentService) RemoveSandboxScratch(executionID string) {
	a.scratch.removeLogged(executionID)
}

func (a *agentService) ReconcileSessions(ctx context.Context) error {
	sessions, err := a.store.ListAgentSessions(ctx)
	if err != nil {
		return err
	}

	liveSessions, err := a.tmux.ListSessions()
	if err != nil {
		return err
	}

	live := make(map[string]bool)
	for _, s := range liveSessions {
		live[s] = true
	}

	commands, _ := a.tmux.PaneCommands()
	for _, s := range sessions {
		if agentForeground(s.AgentKind, commands[s.TmuxSession]) {
			a.foregroundAgents.Store(s.ID, struct{}{})
		}
		exited := false
		if s.Status == "running" && live[s.TmuxSession] && enginetmux.IsShellCommand(commands[s.TmuxSession]) && a.agentStartupOver(s) {
			exited, err = a.tmux.ShellReturned(s.TmuxSession)
			if err != nil {
				return err
			}
		}
		if s.Status == "running" && (!live[s.TmuxSession] || exited) {
			log.Printf("agent ended task=%s session=%s foreground=%q", s.TaskID, s.TmuxSession, commands[s.TmuxSession])
			if err := a.endGoneSession(ctx, s, "dead"); err != nil {
				return err
			}
		}
	}

	reconciled, err := a.store.ReconcileLostExecutions(ctx)
	if err != nil {
		return err
	}
	if reconciled > 0 {
		log.Printf("executions: terminalized %d orphaned running execution(s) as lost", reconciled)
	}
	if cleared, err := a.scratch.Sweep(ctx, StoreExecutionStatus(a.store)); err != nil {
		log.Printf("sandbox: sweeping the scratch of ended executions: %v", err)
	} else if cleared > 0 {
		log.Printf("sandbox: removed the scratch of %d ended execution(s)", cleared)
	}
	a.docker.sweepLogged(ctx, StoreExecutionStatus(a.store))
	if cleared, err := a.capabilityFolders.Sweep(ctx, StoreExecutionStatus(a.store)); err != nil {
		log.Printf("capabilities: sweeping the folders of ended executions: %v", err)
	} else if cleared > 0 {
		log.Printf("capabilities: removed the folders of %d ended execution(s)", cleared)
	}
	count, oldest, err := a.store.ExecutionHealth(ctx)
	if err != nil {
		return err
	}
	if count > 0 && oldest != nil && time.Since(*oldest) > 24*time.Hour {
		log.Printf("executions: %d running; oldest started %s", count, oldest.Format(time.RFC3339))
	}
	return nil
}

// endGoneSession ends a running session whose tmux session is gone, as
// status: "dead" for an agent that ended, AgentSessionInterrupted for one a
// crash took. Its execution is lost; an interrupted agent keeps its engram
// session for the agent that resumes it. Whatever owns the agent hears that
// it died.
func (a *agentService) endGoneSession(ctx context.Context, s store.AgentSession, status string) error {
	return a.endGoneSessionFor(ctx, s, status, legacyAgentExited)
}

// endGoneSessionFor is endGoneSession, failing the steps that wait on an
// ended agent with stepReason. An interrupted agent's agent.run steps are
// suspended instead, until it is resumed.
func (a *agentService) endGoneSessionFor(ctx context.Context, s store.AgentSession, status, stepReason string) error {
	if s.ExecutionID != "" {
		endCtx := withRunEndReason(ctx, store.RunExited)
		if status == store.AgentSessionInterrupted {
			endCtx = withRunEndReason(withOperatorItemsKept(withEngramSessionKept(ctx)), store.RunInterrupted)
		}
		if err := a.EndExecution(endCtx, s.ExecutionID, store.ExecutionLost); err != nil {
			return err
		}
	}
	if err := a.store.UpdateAgentSessionStatusInSlot(ctx, s.TaskID, s.Slot, status); err != nil {
		return err
	}
	a.foregroundAgents.Delete(s.ID)
	log.Printf("agent ended task=%s session=%s status=%s", s.TaskID, s.TmuxSession, status)
	if err := a.settleWaitingAttempts(ctx, s, status, stepReason); err != nil {
		return err
	}
	if a.bus != nil && IsNamedSlot(s.Slot) {
		a.bus.PublishSlotAgentDied(s.TaskID, s.Slot)
		return nil
	}
	// Notify swarm orchestrator that an agent died (best-effort).
	if a.bus != nil {
		parent := ""
		if s.ParentTaskID != nil {
			parent = *s.ParentTaskID
		}
		subtask := ""
		if s.SubtaskID != nil {
			subtask = *s.SubtaskID
		}
		a.bus.PublishAgentDied(s.TaskID, parent, subtask, s.Role)
	}
	return nil
}

// settleWaitingAttempts ends, or suspends, the workflow steps that wait on
// an agent session that has ended with status.
func (a *agentService) settleWaitingAttempts(ctx context.Context, s store.AgentSession, status, stepReason string) error {
	attempts, err := a.store.ListWaitingWorkflowAttemptsByAgentSession(ctx, s.ID)
	if err != nil {
		return err
	}
	for _, attempt := range attempts {
		// A step that waits for its agent to end (wait_for: ended) ends on
		// the workflow host's check; one on an agent no workflow owns waits
		// through an interruption, and binds again when it is resumed
		// (LEG-485). A wait that cannot be read is left to the host too,
		// which reads the tables again: failing or suspending it here could
		// end a step that waits for exactly this.
		signals, err := a.store.WorkflowStepWaitSignals(ctx, attempt.RunID, attempt.Path)
		unreadable := err != nil && !errors.Is(err, store.ErrNotFound)
		if unreadable {
			log.Printf("workflow run %s step %s: reading what it waits for as its agent ended: %v; left to the workflow host", attempt.RunID, attempt.Path, err)
		}
		noWorkflowOwnsAgent := plainTaskAgent(s) || !workflowAgentStep(attempt.ExecutorType)
		waitsThroughInterruption := status == store.AgentSessionInterrupted && len(signals) > 0 && noWorkflowOwnsAgent
		if unreadable || slices.Contains(signals, "ended") || waitsThroughInterruption {
			if a.bus != nil {
				a.bus.PublishWorkflowChanged(attempt.RunID)
			}
			continue
		}
		if status == store.AgentSessionInterrupted && workflowAgentStep(attempt.ExecutorType) {
			if err := a.store.SuspendWorkflowStep(ctx, attempt.RunID, attempt.Path, attempt.ID, WorkflowSuspendedReason); err != nil && !errors.Is(err, store.ErrWorkflowStateConflict) {
				return err
			}
			log.Printf("workflow agent interrupted run=%s step=%s attempt=%s: step suspended", attempt.RunID, attempt.Path, attempt.ID)
			if a.bus != nil {
				a.bus.PublishWorkflowChanged(attempt.RunID)
			}
			continue
		}
		// A held step's signal is in (LEG-727): its agent's end releases it,
		// which the workflow host does.
		failure := store.StepFailure{Message: stepReason}
		if stepReason != WorkflowAgentStoppedReason && a.trialAgent(ctx, s) {
			// A trial's agent its tool ended, not the operator: the trial
			// ends unscored: infra (LEG-1031).
			failure = store.StepFailure{Message: WorkflowStepAgentError + ": " + s.AgentKind + ": the agent ended before the step completed (" + stepReason + ")", Code: WorkflowStepAgentError, Final: true}
		}
		if err := a.failUnlessHeld(ctx, attempt, failure); err != nil {
			return err
		}
		if a.bus != nil {
			a.bus.PublishWorkflowChanged(attempt.RunID)
		}
	}
	return nil
}

// failUnlessHeld fails a step whose agent ended before completing it,
// unless it is held.
func (a *agentService) failUnlessHeld(ctx context.Context, attempt store.WorkflowStepAttempt, failure store.StepFailure) error {
	if held, err := a.settleHeld(ctx, attempt); err != nil || held {
		return err
	}
	if _, err := a.store.FailWorkflowStepWith(ctx, attempt.RunID, attempt.Path, attempt.ID, failure); err != nil && !errors.Is(err, store.ErrWorkflowStateConflict) {
		return err
	}
	log.Printf("workflow agent exited run=%s step=%s attempt=%s", attempt.RunID, attempt.Path, attempt.ID)
	return nil
}

// ListAgentsByParent returns all agent sessions whose parent_task_id matches.
// Useful for swarm coordination snapshots.
func (a *agentService) ListAgentsByParent(ctx context.Context, parentTaskID string) ([]AgentSession, error) {
	all, err := a.ListAgents(ctx)
	if err != nil {
		return nil, err
	}
	// Hit the DB directly for the filter — agent_sessions doesn't expose parent in ListAgentSessions output.
	rows, err := a.store.ListAgentSessions(ctx)
	if err != nil {
		return nil, err
	}
	parentByTask := make(map[string]string)
	for _, r := range rows {
		if r.ParentTaskID != nil {
			parentByTask[r.TaskID] = *r.ParentTaskID
		}
	}
	var result []AgentSession
	for _, s := range all {
		if parentByTask[s.TaskID] == parentTaskID && parentTaskID != "" {
			result = append(result, s)
		}
	}
	return result, nil
}

func (a *agentService) GetTaskDurations(ctx context.Context, taskIDs []string) (map[string]DurationData, error) {
	batch, err := a.store.GetStateDurationsBatch(ctx, taskIDs)
	if err != nil {
		return nil, err
	}
	result := make(map[string]DurationData, len(batch))
	for taskID, durations := range batch {
		result[taskID] = DurationData{
			Working: durations["working"],
			Waiting: durations["waiting"],
			Error:   durations["error"],
		}
	}
	return result, nil
}

func (a *agentService) GetAgentDurations(ctx context.Context, agentIDs []string) (map[string]DurationData, error) {
	places := make([]store.AgentPlace, len(agentIDs))
	for i, id := range agentIDs {
		places[i] = agentIDPlace(id)
	}
	batch, err := a.store.GetAgentStateDurationsBatch(ctx, places)
	if err != nil {
		return nil, err
	}
	result := make(map[string]DurationData, len(batch))
	for i, id := range agentIDs {
		if durations, ok := batch[places[i]]; ok {
			result[id] = DurationData{
				Working: durations[store.ActivityWorking],
				Waiting: durations[store.ActivityWaiting],
				Error:   durations[store.ActivityError],
			}
		}
	}
	return result, nil
}

func (a *agentService) GetAgentSummary(ctx context.Context, excludeTaskID string) (working, waiting, errors, idle int, err error) {
	if err := a.ReconcileSessions(ctx); err != nil {
		return 0, 0, 0, 0, err
	}
	return a.store.GetAgentActivityCounts(ctx, excludeTaskID)
}

func (a *agentService) SetAgentActivity(ctx context.Context, taskID, activity, workingDir string) error {
	sess, err := a.store.GetAgentSessionByTaskID(ctx, taskID)
	if err != nil {
		return err
	}
	if sess.ExecutionID == "" {
		return errors.New("running agent session has no execution identity")
	}
	// Legato's plugin or mod reports this session; its events own the
	// state and its background jobs (docs/ai/agent-states.md).
	if sess.HookSource == store.HookSourcePlugin || sess.HookSource == store.HookSourceMod {
		return nil
	}
	oldActivity := sess.Activity

	if err := a.store.UpdateAgentActivity(ctx, taskID, activity); err != nil {
		if errors.Is(err, store.ErrAgentStateIgnored) {
			return nil
		}
		return fmt.Errorf("updating agent activity: %w", err)
	}
	if err := a.store.RecordExecutionActivity(ctx, sess.ExecutionID, activity, workingDir); err != nil {
		return fmt.Errorf("recording execution activity: %w", err)
	}
	if a.bus != nil {
		a.bus.PublishAgentActivityChanged(taskID, activity)
	}

	turnEnded := oldActivity == store.ActivityWorking && (activity == store.ActivityWaiting || activity == "")
	newError := activity == store.ActivityError && oldActivity != store.ActivityError
	if turnEnded || newError {
		a.maybeNotify(taskID, activity)
	}
	return nil
}

// NotificationContext identifies the parent task and, for child agents, the
// human-readable actor that became ready.
type NotificationContext struct {
	TaskID string
	Actor  string
}

// MaybeNotify sends notifications when an agent becomes ready or enters error.
// pushNotifier is gated by per-task notify preference and rate limits;
// osNotifier fires unconditionally when configured.
func MaybeNotify(store *store.Store, pushNotifier, osNotifier Notifier, taskID, activity string) {
	MaybeNotifyAgent(store, pushNotifier, osNotifier, NotificationContext{TaskID: taskID}, activity)
}

// MaybeNotifyAgent sends a readiness or error notification with optional child-agent context.
func MaybeNotifyAgent(db *store.Store, pushNotifier, osNotifier Notifier, notification NotificationContext, activity string) {
	// An eval's agent is told of nowhere (IsEval); a mark that cannot be
	// read tells nothing either, rather than an eval's agent to the phone.
	if eval, err := IsEval(context.Background(), db, notification.TaskID); err != nil || eval {
		return
	}
	label := notification.TaskID
	if task, err := db.GetTask(context.Background(), notification.TaskID); err == nil && task.Title != "" {
		label = task.Title
	}

	actor := label
	if notification.Actor != "" {
		actor = notification.Actor + " for " + label
	}
	title := "Agent ready"
	msg := fmt.Sprintf("Agent %s is now waiting", actor)
	switch activity {
	case "":
		msg = fmt.Sprintf("Agent %s is now idle", actor)
	case store.ActivityError:
		title = "Agent error"
		msg = fmt.Sprintf("Agent %s had an error", actor)
	}

	if pushNotifier != nil && pushNotifier.Configured() {
		enabled, err := db.GetTaskNotifyEnabled(context.Background(), notification.TaskID)
		if err == nil && enabled && pushNotifier.CanNotify(notification.TaskID) {
			_ = pushNotifier.Notify(title, msg)
		}
	}

	if osNotifier != nil && osNotifier.Configured() {
		_ = osNotifier.Notify(title, msg)
	}
}

func (a *agentService) maybeNotify(taskID, activity string) {
	MaybeNotify(a.store, a.notifier, a.osNotifier, taskID, activity)
}

func (a *agentService) SetTaskNotifyEnabled(ctx context.Context, taskID string, enabled bool) error {
	return a.store.UpdateTaskNotifyEnabled(ctx, taskID, enabled)
}

func (a *agentService) GetTaskNotifyEnabled(ctx context.Context, taskID string) (bool, error) {
	return a.store.GetTaskNotifyEnabled(ctx, taskID)
}

func (a *agentService) CaptureOutput(ctx context.Context, taskID string) (string, error) {
	session, err := slotSession(ctx, a.store, taskID)
	if err != nil {
		return "", err
	}
	return a.tmux.CaptureWithEscapes(session.TmuxSession)
}

func (a *agentService) AttachCmd(ctx context.Context, taskID string) (*exec.Cmd, error) {
	session, err := slotSession(ctx, a.store, taskID)
	if err != nil {
		return nil, err
	}
	return a.tmux.Attach(session.TmuxSession), nil
}

// GetStateTimeline reads one agent's bucketed state labels: its task's
// slot's executions.
func (a *agentService) GetStateTimeline(ctx context.Context, agentID string, window time.Duration, buckets int) ([]string, error) {
	return a.store.GetAgentStateTimeline(ctx, agentIDPlace(agentID), window, buckets)
}

// agentIDPlace is the task and slot an agent ID names.
func agentIDPlace(agentID string) store.AgentPlace {
	taskID, slot := SplitAgentID(agentID)
	return store.AgentPlace{TaskID: taskID, Slot: slot}
}

// ListPeers returns live agents whose launch directories resolve to the same
// Git worktree root as the caller or explicit directory.
func (a *agentService) ListPeers(ctx context.Context, taskID, executionID, directory string) ([]AgentPeer, error) {
	if err := a.ReconcileSessions(ctx); err != nil {
		return nil, fmt.Errorf("reconciling agent sessions: %w", err)
	}
	rows, err := a.store.ListRunningExecutionPeers(ctx)
	if err != nil {
		return nil, err
	}

	callerDir := strings.TrimSpace(directory)
	if callerDir == "" {
		for _, row := range rows {
			if (executionID != "" && row.ExecutionID == executionID) || (executionID == "" && taskID != "" && row.TaskID == taskID && row.Slot == store.SlotMain) {
				callerDir = row.WorkingDir
				break
			}
		}
	}
	if callerDir == "" {
		return nil, errors.New("cannot resolve agent worktree: provide a running task, execution, or directory")
	}
	callerRoot, err := gitWorktreeRoot(callerDir)
	if err != nil {
		return nil, err
	}

	peers := make([]AgentPeer, 0, len(rows))
	for _, row := range rows {
		// The caller itself; the agents of its task's other slots (its
		// reviewer) are its peers too.
		if (executionID != "" && row.ExecutionID == executionID) || (taskID != "" && row.TaskID == taskID && row.Slot == store.SlotMain) {
			continue
		}
		root, rootErr := gitWorktreeRoot(row.WorkingDir)
		if rootErr != nil || root != callerRoot {
			continue
		}
		peer := AgentPeer{
			TaskID: row.TaskID, ExecutionID: row.ExecutionID, Title: row.TaskTitle,
			Kind: row.Kind, Role: row.Role, Activity: row.Activity, WorkingDir: root,
		}
		if IsNamedSlot(row.Slot) {
			peer.Slot, peer.ReadOnly = row.Slot, row.ReadOnly
		}
		peers = append(peers, peer)
	}
	sort.Slice(peers, func(i, j int) bool { return peers[i].TaskID < peers[j].TaskID })
	return peers, nil
}

// SendPeerMessage queues a coordination message so busy structured agents
// receive it at their next supported step boundary.
func (a *agentService) SendPeerMessage(ctx context.Context, senderTaskID, recipientID, message string) error {
	// An eval's agent (a shadow reviewer in the real pass's checkout,
	// LEG-1092) is no one's peer (ListRunningExecutionPeers).
	if mark, err := a.store.ExecutionEvalMark(ctx, recipientID); err != nil {
		return err
	} else if mark != "" {
		return fmt.Errorf("agent address %s is an eval's agent, which is no one's peer", recipientID)
	}
	recipientCtx, recipientTaskID, err := a.resolveAgentAddress(ctx, recipientID)
	if err != nil {
		return err
	}
	if err := a.QueueMessage(recipientCtx, recipientTaskID, formatPeerMessage(senderTaskID, message)); err != nil {
		return err
	}
	// Who messaged whom, never what, for the graph of agents. A message
	// with no sender is the operator's, not coordination between agents.
	if senderTaskID == "" {
		return nil
	}
	// codeeval-ignore lost-errors/log-and-continue: the message is delivered; the row only draws the link on the graph of agents
	if err := a.store.RecordPeerMessage(ctx, senderTaskID, recipientTaskID, time.Now()); err != nil {
		log.Printf("recording peer message %s → %s: %v", senderTaskID, recipientTaskID, err)
		return nil
	}
	if a.peerMessageSent != nil {
		a.peerMessageSent()
	}
	return nil
}

// resolveAgentAddress is the task, and the context that addresses its slot,
// of the agent an address names: a task ID (its main slot), else a running
// execution's ID, whose own slot it keeps, so a reviewer's execution is
// told and not its task's main agent.
func (a *agentService) resolveAgentAddress(ctx context.Context, address string) (context.Context, string, error) {
	if _, err := a.store.GetAgentSessionByTaskID(ctx, address); err == nil {
		return ctx, address, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return ctx, "", err
	}
	execution, err := a.store.GetExecution(ctx, address)
	if err != nil {
		return ctx, "", fmt.Errorf("agent address %s: %w", address, err)
	}
	if execution.Status != store.ExecutionRunning || execution.ExecutionTaskID == "" || execution.AgentSessionID == nil {
		return ctx, "", fmt.Errorf("execution %s is not a live addressable agent", address)
	}
	session, err := a.store.GetAgentSessionByID(ctx, *execution.AgentSessionID)
	if err != nil || session.Status != "running" || session.TaskID != execution.ExecutionTaskID {
		return ctx, "", fmt.Errorf("execution %s is not linked to a live agent session", address)
	}
	if IsNamedSlot(session.Slot) {
		ctx = WithAgentSlot(ctx, session.Slot)
	}
	return ctx, execution.ExecutionTaskID, nil
}

// QueueMessageTo queues a message, as it is, for the agent an address names
// (a task ID for its main slot, or a running execution's ID), as
// SendPeerMessage delivers: the message carries its own tag. The Reeve
// stand-in (EvalReeve) answers through it.
func (a *agentService) QueueMessageTo(ctx context.Context, address, message string) error {
	recipientCtx, recipientTaskID, err := a.resolveAgentAddress(ctx, address)
	if err != nil {
		return err
	}
	return a.QueueMessage(recipientCtx, recipientTaskID, message)
}

// formatPeerMessage frames another agent's words for delivery. The opening
// `[legato peer <sender>]` tag tells them from Legato's own `[legato ...]`
// messages and from what a person typed; the footer tells the recipient how
// to answer.
func formatPeerMessage(senderTaskID, message string) string {
	message = strings.TrimSpace(message)
	if senderTaskID == "" {
		return "[legato peer] " + message + "\n\n---\nAgent-to-agent message. Reply with `legato agent message <task-id> \"<reply>\"`."
	}
	return fmt.Sprintf("[legato peer %s] %s\n\n---\nAgent-to-agent message from `%s`. Reply with `legato agent message %s \"<reply>\"`.", senderTaskID, message, senderTaskID, senderTaskID)
}

// BroadcastToPeers sends a non-urgent message to every current worktree peer
// and preserves failures for callers without undoing successful deliveries.
func (a *agentService) BroadcastToPeers(ctx context.Context, taskID, executionID, directory, message string) (AgentBroadcastResult, error) {
	peers, err := a.ListPeers(ctx, taskID, executionID, directory)
	if err != nil {
		return AgentBroadcastResult{}, err
	}
	result := AgentBroadcastResult{Delivered: []string{}, Failed: []AgentDeliveryFailure{}}
	for _, peer := range peers {
		// A peer in a named slot is addressed by its task, which is the
		// main slot's agent; a read-only one is told nothing.
		if peer.Slot != "" {
			continue
		}
		if err := a.SendPeerMessage(ctx, taskID, peer.TaskID, message); err != nil {
			result.Failed = append(result.Failed, AgentDeliveryFailure{TaskID: peer.TaskID, Error: err.Error()})
			continue
		}
		result.Delivered = append(result.Delivered, peer.TaskID)
	}
	return result, nil
}

func gitWorktreeRoot(directory string) (string, error) {
	absolute, err := filepath.Abs(strings.TrimSpace(directory))
	if err != nil {
		return "", fmt.Errorf("resolve working directory: %w", err)
	}
	absolute, err = filepath.EvalSymlinks(filepath.Clean(absolute))
	if err != nil {
		return "", fmt.Errorf("resolve working directory %q: %w", directory, err)
	}
	cmd := exec.Command("git", "rev-parse", "--show-toplevel")
	cmd.Dir = absolute
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("resolve Git worktree for %q: %w: %s", absolute, err, strings.TrimSpace(string(output)))
	}
	root := strings.TrimSpace(string(output))
	if root == "" {
		return "", fmt.Errorf("resolve Git worktree for %q: Git returned an empty path", absolute)
	}
	root, err = filepath.EvalSymlinks(filepath.Clean(root))
	if err != nil {
		return "", fmt.Errorf("resolve Git worktree root %q: %w", root, err)
	}
	return root, nil
}

// SendMessage delivers a text message to the agent through the appropriate
// interaction adapter. For Chimera agents with a discovered endpoint, this
// uses the HTTP API; for all others, it uses tmux send-keys.
func (a *agentService) SendMessage(ctx context.Context, taskID, message string) error {
	if err := a.awaitMessageBinding(ctx, taskID); err != nil {
		return err
	}
	adapter := a.resolveInteractionAdapter(ctx, taskID)
	return adapter.SendMessage(ctx, taskID, message)
}

// InterruptAgent sends an interrupt to the agent's active turn.
// QueueMessage delegates step-boundary delivery to the active interaction adapter.
func (a *agentService) QueueMessage(ctx context.Context, taskID, message string) error {
	if err := a.awaitMessageBinding(ctx, taskID); err != nil {
		return err
	}
	return a.resolveInteractionAdapter(ctx, taskID).QueueMessage(ctx, taskID, message)
}

func (a *agentService) awaitMessageBinding(ctx context.Context, taskID string) error {
	session, err := slotSession(ctx, a.store, taskID)
	if err != nil {
		return err
	}
	if session.NativeOff || (session.ChimeraEndpoint != nil && session.ChimeraSessionID != nil) {
		return nil
	}
	adapter := a.resolveAdapter(session.AgentKind)
	binder, ok := adapter.(NativeBindingAdapter)
	if !ok || !binder.BindsNativeEndpoint() {
		return nil
	}
	if a.awaitNativeEndpoint(ctx, taskID, adapter) {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return fmt.Errorf("Agent %s has not bound its native endpoint; message was not typed into the starting terminal", taskID)
}

func (a *agentService) InterruptAgent(ctx context.Context, taskID string) error {
	adapter := a.resolveInteractionAdapter(ctx, taskID)
	return adapter.Interrupt(ctx, taskID)
}

// ResolvePermission resolves a pending permission request for the agent.
func (a *agentService) ResolvePermission(ctx context.Context, taskID, requestID string, action PermissionAction) error {
	adapter := a.resolveInteractionAdapter(ctx, taskID)
	return adapter.ResolvePermission(ctx, taskID, requestID, action)
}

// AnswerQuestion answers a question the agent put to the person.
func (a *agentService) AnswerQuestion(ctx context.Context, taskID, requestID string, answer QuestionAnswer) error {
	return a.resolveInteractionAdapter(ctx, taskID).AnswerQuestion(ctx, taskID, requestID, answer)
}

// HasChimeraEndpoint returns true if the agent has a discovered Chimera
// endpoint, meaning the web UI should render the structured panel.
func (a *agentService) HasChimeraEndpoint(ctx context.Context, taskID string) bool {
	session, err := slotSession(ctx, a.store, taskID)
	if err != nil {
		return false
	}
	return session.ChimeraEndpoint != nil && session.ChimeraSessionID != nil
}

// ChimeraBindingInvalidator conditionally clears a stale native binding.
type ChimeraBindingInvalidator interface {
	InvalidateChimeraBinding(ctx context.Context, agentSessionID int, expectedSessionID, expectedEndpoint string) (bool, error)
}

// NativeDowngrader switches an agent to its terminal on purpose: unlike an
// invalidated binding, a restart of Legato does not bind it again.
type NativeDowngrader interface {
	DowngradeToTmux(ctx context.Context, agentSessionID int, expectedSessionID, expectedEndpoint string) (bool, error)
}

func (a *agentService) DowngradeToTmux(ctx context.Context, agentSessionID int, expectedSessionID, expectedEndpoint string) (bool, error) {
	return a.store.KeepAgentSessionOnTmux(ctx, agentSessionID, expectedSessionID, expectedEndpoint)
}

// InvalidateChimeraBinding clears an unusable native binding only while the
// active agent row still matches the endpoint and session observed by its caller.
func (a *agentService) InvalidateChimeraBinding(ctx context.Context, agentSessionID int, expectedSessionID, expectedEndpoint string) (bool, error) {
	return a.store.ClearChimeraDiscoveryForSession(ctx, agentSessionID, expectedSessionID, expectedEndpoint)
}

// AgentEnvironmentProvider exposes the exact launch environment of an active
// agent to out-of-process interactions such as web bang commands.
type AgentEnvironmentProvider interface {
	GetAgentEnvironment(ctx context.Context, taskID string) ([]string, error)
}

type tmuxEnvironmentReader interface {
	SessionEnvironment(sessionName string) ([]string, error)
}

// GetAgentEnvironment returns the exact environment stored on the active tmux
// session. SpawnAgent writes all injected variables there, so later consumers
// automatically inherit additions without maintaining a second variable list.
func (a *agentService) GetAgentEnvironment(ctx context.Context, taskID string) ([]string, error) {
	session, err := slotSession(ctx, a.store, taskID)
	if err != nil {
		return nil, err
	}
	reader, ok := a.tmux.(tmuxEnvironmentReader)
	if !ok {
		return nil, fmt.Errorf("tmux session environment is unavailable")
	}
	return reader.SessionEnvironment(session.TmuxSession)
}

// GetAgentSession returns the raw agent session row for the given task.
func (a *agentService) GetAgentSession(ctx context.Context, taskID string) (*store.AgentSession, error) {
	return slotSession(ctx, a.store, taskID)
}

// resolveInteractionAdapter returns the appropriate interaction adapter
// for the given task. Chimera agents with a discovered endpoint use the
// Chimera adapter; all others use the send-keys adapter.
func (a *agentService) resolveInteractionAdapter(ctx context.Context, taskID string) AgentInteraction {
	if a.HasChimeraEndpoint(ctx, taskID) && a.chimeraAdapter != nil {
		return a.chimeraAdapter
	}
	return a.sendKeysAdapter
}

// discoverChimeraLockfile polls ~/.chimera/instances/ for a lockfile written
// by the Chimera interactive command running in the agent's tmux session.
// When found, it persists the endpoint and session ID on the agent session
// row so the web UI can proxy the SSE stream and send follow-ups via HTTP.
//
// The lockfile is named <pid>.json and contains the server URL and session
// ID. We don't know the PID ahead of time, so we scan the instances directory
// for the exact session ID assigned before launch.
func snapshotChimeraLockfiles() map[string]bool {
	preExisting := map[string]bool{}
	home, err := os.UserHomeDir()
	if err != nil {
		return preExisting
	}
	entries, err := os.ReadDir(filepath.Join(home, ".chimera", "instances"))
	if err != nil {
		return preExisting
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".json") {
			preExisting[entry.Name()] = true
		}
	}
	return preExisting
}

var (
	ErrChimeraDiscoveryNotFound  = errors.New("no verified Chimera instance found")
	ErrChimeraDiscoveryAmbiguous = errors.New("multiple verified Chimera instances found")
)

// ErrSandboxNoBroker refuses a sandboxed agent that would start without the
// host broker's socket and token: inside the sandbox every legato command
// needs them (LEG-668).
var ErrSandboxNoBroker = errors.New("this sandboxed agent would have no Legato broker: Legato has not finished starting; retry the step")

const chimeraDiscoveryRequestTimeout = 2 * time.Second

type operatorUpgradeKey struct{}

// WithOperatorUpgrade marks a discovery as the operator's own upgrade of an
// agent to its native panel. Only such a discovery may bind an agent the
// operator switched to its terminal (native_off), and it ends that switch;
// every other discovery leaves such an agent where the operator put it.
func WithOperatorUpgrade(ctx context.Context) context.Context {
	return context.WithValue(ctx, operatorUpgradeKey{}, true)
}

func isOperatorUpgrade(ctx context.Context) bool {
	upgrade, _ := ctx.Value(operatorUpgradeKey{}).(bool)
	return upgrade
}

// bindDiscovered binds an unbound row to a verified Chimera endpoint, with
// the operator's authority when the discovery is theirs.
func (a *agentService) bindDiscovered(ctx context.Context, agentSessionID int, sessionID, endpoint string) (bool, error) {
	if isOperatorUpgrade(ctx) {
		return a.store.UpgradeChimeraDiscoveryIfUnbound(ctx, agentSessionID, sessionID, endpoint)
	}
	return a.store.BindChimeraDiscoveryIfUnbound(ctx, agentSessionID, sessionID, endpoint)
}

// bindBridge binds a verified bridge to the exact row, with the operator's
// authority when the discovery is theirs.
func (a *agentService) bindBridge(ctx context.Context, agentSessionID int, sessionID, endpoint string) error {
	if isOperatorUpgrade(ctx) {
		return a.store.UpdateChimeraDiscoveryForSession(ctx, agentSessionID, sessionID, endpoint)
	}
	bound, err := a.store.BindNativeEndpointUnlessOff(ctx, agentSessionID, sessionID, endpoint)
	if err != nil {
		return err
	}
	if !bound {
		return store.ErrNotFound
	}
	return nil
}

// DiscoverChimera binds the active task agent to its native endpoint. For a
// Chimera agent it scans all current Chimera lockfiles and upgrades only when
// exactly one live endpoint serves the task-bound session; a Claude Code,
// Codex or ACP agent is bound to the bridge its session started (see
// discoverClaudeBridge, discoverCodexBridge and discoverBridge).
func (a *agentService) DiscoverChimera(ctx context.Context, taskID string) error {
	session, err := slotSession(ctx, a.store, taskID)
	if err != nil {
		return err
	}
	if session.AgentKind == claudeCodeAgentKind {
		return a.discoverClaudeBridge(ctx, taskID, session.ID)
	}
	if session.AgentKind == codexAgentKind {
		return a.discoverCodexBridge(ctx, taskID, session.ID)
	}
	if isACPAgentKind(session.AgentKind) {
		return a.discoverBridge(ctx, taskID, session.ID, "ACP", acpbridge.ReadLockfile)
	}
	task, err := a.store.GetTask(ctx, session.TaskID)
	if err != nil {
		return err
	}
	expectedName := AgentSlotKey(session.TaskID, session.Slot)
	if task.Ephemeral {
		expectedName = ""
	}
	return a.discoverChimeraFromLockfiles(ctx, taskID, session.ID, expectedName, nil)
}

func (a *agentService) discoverChimeraFromLockfiles(ctx context.Context, taskID string, agentSessionID int, expectedSessionName string, excluded map[string]bool) error {
	secret, _, err := a.store.GetChimeraLaunchSecret(ctx, agentSessionID)
	if err != nil {
		return fmt.Errorf("reading Chimera launch authentication: %w", err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("locating Chimera instances: %w", err)
	}
	entries, err := os.ReadDir(filepath.Join(home, ".chimera", "instances"))
	if err != nil {
		if os.IsNotExist(err) {
			return ErrChimeraDiscoveryNotFound
		}
		return fmt.Errorf("reading Chimera instances: %w", err)
	}

	type candidate struct {
		sessionID string
		endpoint  string
	}
	valid := make([]candidate, 0, 1)
	seenEndpoints := map[string]bool{}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") || excluded[entry.Name()] {
			continue
		}
		data, err := os.ReadFile(filepath.Join(home, ".chimera", "instances", entry.Name()))
		if err != nil {
			continue
		}
		lf, err := chimera.ParseLockfile(data)
		if err != nil || seenEndpoints[lf.URL] || !isLoopbackHTTPURL(lf.URL) {
			continue
		}
		seenEndpoints[lf.URL] = true
		endpoint := lf.URL
		if secret != "" {
			endpoint = strings.TrimRight(lf.URL, "/") + "/" + url.PathEscape(secret)
		}
		if !nativeEndpointServes(ctx, endpoint, lf.SessionID, expectedSessionName) {
			// Older Chimera ignores the secret variable and still serves a bare URL.
			if secret == "" || !nativeEndpointServes(ctx, lf.URL, lf.SessionID, expectedSessionName) {
				continue
			}
			endpoint = lf.URL
		}
		valid = append(valid, candidate{sessionID: lf.SessionID, endpoint: endpoint})
	}

	if len(valid) == 0 {
		return ErrChimeraDiscoveryNotFound
	}
	if len(valid) > 1 {
		return ErrChimeraDiscoveryAmbiguous
	}
	if bound, err := a.bindDiscovered(ctx, agentSessionID, valid[0].sessionID, valid[0].endpoint); err != nil {
		return fmt.Errorf("persisting Chimera discovery: %w", err)
	} else if !bound {
		return store.ErrNotFound
	}
	if err := a.store.RemoveChimeraLaunchSecretFile(ctx, agentSessionID); err != nil {
		return fmt.Errorf("removing Chimera bootstrap secret: %w", err)
	}
	if a.bus != nil {
		a.bus.PublishAgentChimeraDiscovered(taskID)
	}
	return nil
}

// nativeEndpointServes reports whether endpoint is a live native-protocol
// instance serving a session under the expected name. The snapshot is fetched
// by the advertised session ID and verified by name, which Chimera preserves
// from --session-name while the ID may be random on collision.
func nativeEndpointServes(ctx context.Context, endpoint, sessionID, expectedSessionName string) bool {
	requestCtx, cancel := context.WithTimeout(ctx, chimeraDiscoveryRequestTimeout)
	defer cancel()
	httpClient := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	client := chimera.NewClientWithHTTPClient(endpoint, httpClient)
	if _, err := client.GetInstance(requestCtx); err != nil {
		return false
	}
	snapshot, err := client.GetSession(requestCtx, sessionID)
	return err == nil && (expectedSessionName == "" || snapshot.Name == expectedSessionName)
}

func isLoopbackHTTPURL(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "http" || parsed.Host == "" || parsed.User != nil {
		return false
	}
	host := parsed.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (a *agentService) discoverChimeraLockfile(ctx context.Context, taskID, expectedSessionName string, preExisting map[string]bool) {
	activeSession, err := slotSession(ctx, a.store, taskID)
	if err != nil {
		return
	}
	// Give the mod first refusal. Legacy adapters start discovery immediately.
	if binder, ok := a.resolveAdapter(activeSession.AgentKind).(NativeBindingAdapter); ok && binder.BindsNativeEndpoint() {
		deadline := time.Now().Add(a.chimeraModWait)
		for time.Now().Before(deadline) {
			current, err := slotSession(ctx, a.store, taskID)
			if err != nil || current.ID != activeSession.ID || current.Status != "running" || current.NativeOff || current.ChimeraEndpoint != nil || current.ChimeraSessionID != nil {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(nativeBindPoll):
			}
		}
	}
	// Poll for up to 30 seconds — Chimera may take a few seconds to boot.
	for i := 0; i < 60; i++ {
		// Stop once the agent is gone or replaced: its endpoint is no one's
		// to find now, and every poll asks each instance on the machine.
		if current, err := slotSession(ctx, a.store, taskID); err != nil || current.ID != activeSession.ID || current.Status != "running" || current.NativeOff || current.ChimeraEndpoint != nil || current.ChimeraSessionID != nil {
			return
		}
		if err := a.discoverChimeraFromLockfiles(ctx, taskID, activeSession.ID, expectedSessionName, preExisting); err == nil {
			log.Printf("chimera lockfile discovered for %s", taskID)
			return
		} else if !errors.Is(err, ErrChimeraDiscoveryNotFound) {
			log.Printf("chimera lockfile discovery for %s: %v", taskID, err)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
	log.Printf("chimera lockfile discovery for %s: timed out after 30s", taskID)
}
