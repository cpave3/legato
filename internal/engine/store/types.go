package store

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"time"
)

// CodeContext identifies the local repository state associated with a task.
type CodeContext struct {
	Repo         string `json:"repo,omitempty"`
	Branch       string `json:"branch,omitempty"`
	HeadSHA      string `json:"head_sha,omitempty"`
	WorkingDir   string `json:"working_dir,omitempty"`
	BaseBranch   string `json:"base_branch,omitempty"`
	RepoSource   string `json:"repo_source,omitempty"`
	BranchSource string `json:"branch_source,omitempty"`
	LinkedAt     string `json:"linked_at,omitempty"`
	UpdatedAt    string `json:"updated_at,omitempty"`
}

// MarshalCodeContext serializes task code context for storage.
func MarshalCodeContext(context *CodeContext) (*string, error) {
	if context == nil {
		return nil, nil
	}
	data, err := json.Marshal(context)
	if err != nil {
		return nil, err
	}
	raw := string(data)
	return &raw, nil
}

// ParseCodeContext deserializes task code context.
func ParseCodeContext(raw *string) (*CodeContext, error) {
	if raw == nil || *raw == "" {
		return nil, nil
	}
	var context CodeContext
	if err := json.Unmarshal([]byte(*raw), &context); err != nil {
		return nil, err
	}
	return &context, nil
}

// PRMeta holds PR tracking metadata stored as JSON in the pr_meta column.
type PRMeta struct {
	Repo         string `json:"repo,omitempty"` // owner/repo format
	Branch       string `json:"branch"`
	PRNumber     int    `json:"pr_number,omitempty"`
	PRURL        string `json:"pr_url,omitempty"`
	State        string `json:"state,omitempty"` // OPEN, MERGED, CLOSED, or ""
	IsDraft      bool   `json:"is_draft,omitempty"`
	CommentCount int    `json:"comment_count,omitempty"`
	// Base is the branch the PR merges into: main, or the head of the PR
	// below it in a stack; "" for a PR fetched before it was kept.
	Base        string `json:"base,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty"` // RFC3339
	HeadSHA     string `json:"head_sha,omitempty"`   // commit SHA recorded at link time — anchors PR discovery
	LinkedAt    string `json:"linked_at,omitempty"`  // RFC3339 time the link was created — PRs created before this are rejected during discovery
	Pinned      bool   `json:"pinned,omitempty"`     // explicit/legacy numbered links are refreshed but not rediscovered
	MatchMethod string `json:"match_method,omitempty"`
	SyncOutcome string `json:"sync_outcome,omitempty"`
	SyncError   string `json:"sync_error,omitempty"`
	// Head is the PR's head commit as last fetched (HeadSHA stays the one
	// recorded at link time): a push changes it.
	Head string `json:"head,omitempty"`
	// CreatedAt is when the PR was opened on GitHub (RFC3339), "" for one
	// fetched before it was kept.
	CreatedAt string `json:"created_at,omitempty"`
	// Author is who opened the PR on GitHub, as REST names them (an App is
	// "<slug>[bot]"); "" for a PR fetched before it was kept.
	Author string `json:"author,omitempty"`
	// MergedAt is when the PR merged on GitHub (RFC3339), "" for one that
	// has not, or that merged before it was kept. UpdatedAt is no such
	// thing: it is when this metadata last changed.
	MergedAt string `json:"merged_at,omitempty"`
}

// MarshalPRMeta serializes PRMeta to a JSON string pointer for storage.
func MarshalPRMeta(m *PRMeta) (*string, error) {
	if m == nil {
		return nil, nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	s := string(b)
	return &s, nil
}

// ParsePRMeta deserializes a pr_meta JSON string into a PRMeta struct.
func ParsePRMeta(raw *string) (*PRMeta, error) {
	if raw == nil || *raw == "" {
		return nil, nil
	}
	var m PRMeta
	if err := json.Unmarshal([]byte(*raw), &m); err != nil {
		return nil, err
	}
	return &m, nil
}

type Task struct {
	ID                  string  `db:"id"`
	Title               string  `db:"title"`
	Description         string  `db:"description"`
	DescriptionMD       string  `db:"description_md"`
	RemoteDescriptionMD string  `db:"remote_description_md"`
	Status              string  `db:"status"`
	Priority            string  `db:"priority"`
	SortOrder           int     `db:"sort_order"`
	Provider            *string `db:"provider"`
	RemoteID            *string `db:"remote_id"`
	RemoteMeta          *string `db:"remote_meta"`
	Metadata            *string `db:"metadata"`
	PRMeta              *string `db:"pr_meta"`
	CodeContext         *string `db:"code_context"`
	WorkspaceID         *int    `db:"workspace_id"`
	ArchivedAt          *string `db:"archived_at"`
	Ephemeral           bool    `db:"ephemeral"`
	// Kind is "" for an ordinary task, TaskKindReeve for a Reeve session.
	Kind               string  `db:"kind"`
	SwarmWorkingDir    *string `db:"swarm_working_dir"`
	SwarmActiveStep    int     `db:"swarm_active_step"`
	Group              *string `db:"task_group"`
	WorktreePrimaryDir *string `db:"worktree_primary_dir"`
	WorktreePath       *string `db:"worktree_path"`
	WorktreeBranch     *string `db:"worktree_branch"`
	WorktreeBaseBranch *string `db:"worktree_base_branch"`
	CreatedAt          string  `db:"created_at"`
	UpdatedAt          string  `db:"updated_at"`
}

type ReflectionRequestStatus string

const (
	ReflectionRequestPending     ReflectionRequestStatus = "pending"
	ReflectionRequestSubmitted   ReflectionRequestStatus = "submitted"
	ReflectionRequestUnavailable ReflectionRequestStatus = "unavailable"
)

// LearningReflectionRequest is a durable callback target for one workflow attempt.
type LearningReflectionRequest struct {
	ID               string                  `db:"id" json:"id"`
	WorkflowRunID    string                  `db:"workflow_run_id" json:"workflow_run_id"`
	StepID           string                  `db:"step_id" json:"step_id"`
	AttemptID        string                  `db:"attempt_id" json:"attempt_id"`
	TaskID           string                  `db:"task_id" json:"task_id"`
	AgentSessionID   *int                    `db:"agent_session_id" json:"agent_session_id,omitempty"`
	SchemaVersion    int                     `db:"schema_version" json:"schema_version"`
	Prompt           string                  `db:"prompt" json:"prompt"`
	Status           ReflectionRequestStatus `db:"status" json:"status"`
	ObservationsJSON string                  `db:"observations_json" json:"observations_json"`
	Error            string                  `db:"error" json:"error,omitempty"`
	DeliveredAt      *string                 `db:"delivered_at" json:"delivered_at,omitempty"`
	SubmittedAt      *string                 `db:"submitted_at" json:"submitted_at,omitempty"`
	CreatedAt        string                  `db:"created_at" json:"created_at"`
	UpdatedAt        string                  `db:"updated_at" json:"updated_at"`
}

type LearningEvidence struct {
	ID             string `db:"id" json:"id"`
	SourceKind     string `db:"source_kind" json:"source_kind"`
	SourceRef      string `db:"source_ref" json:"source_ref"`
	Content        string `db:"content" json:"content"`
	ContentDigest  string `db:"content_digest" json:"content_digest"`
	Author         string `db:"author" json:"author"`
	TaskID         string `db:"task_id" json:"task_id,omitempty"`
	AgentSessionID *int   `db:"agent_session_id" json:"agent_session_id,omitempty"`
	WorkflowRunID  string `db:"workflow_run_id" json:"workflow_run_id,omitempty"`
	ProjectKey     string `db:"project_key" json:"project_key,omitempty"`
	ProjectLabel   string `db:"project_label" json:"project_label,omitempty"`
	MetadataJSON   string `db:"metadata_json" json:"metadata_json,omitempty"`
	CreatedAt      string `db:"created_at" json:"created_at"`
}

type Learning struct {
	ID                  string   `db:"id" json:"id"`
	Scope               string   `db:"scope" json:"scope"`
	ProjectKey          string   `db:"project_key" json:"project_key,omitempty"`
	Kind                string   `db:"kind" json:"kind"`
	Category            string   `db:"category" json:"category,omitempty"`
	Tags                []string `db:"-" json:"tags"`
	Claim               string   `db:"claim" json:"claim"`
	Rationale           string   `db:"rationale" json:"rationale,omitempty"`
	Status              string   `db:"status" json:"status"`
	Confidence          float64  `db:"confidence" json:"confidence"`
	PromptEnabled       bool     `db:"prompt_enabled" json:"prompt_enabled"`
	PromptDecided       bool     `db:"prompt_decided" json:"prompt_decided"`
	Revision            int      `db:"revision" json:"revision"`
	CanonicalLearningID *string  `db:"canonical_learning_id" json:"canonical_learning_id,omitempty"`
	CuratorRunID        string   `db:"curator_run_id" json:"curator_run_id,omitempty"`
	CreatedAt           string   `db:"created_at" json:"created_at"`
	UpdatedAt           string   `db:"updated_at" json:"updated_at"`
}

type LearningEmbedding struct {
	LearningID    string    `db:"learning_id" json:"learning_id"`
	Revision      int       `db:"revision" json:"revision"`
	ContentDigest string    `db:"content_digest" json:"content_digest"`
	Provider      string    `db:"provider" json:"provider,omitempty"`
	Model         string    `db:"model" json:"model"`
	Dimensions    int       `db:"dimensions" json:"dimensions"`
	VectorJSON    string    `db:"vector_json" json:"-"`
	Vector        []float32 `db:"-" json:"-"`
	Status        string    `db:"status" json:"status"`
	Error         string    `db:"error" json:"error,omitempty"`
	UpdatedAt     string    `db:"updated_at" json:"updated_at"`
}

type SemanticLearningResult struct {
	Learning Learning
	Score    float64
}

// LearningCurationGeneration is the durable, attempt-scoped input and result of
// one curator run. PacketJSON and OperationsJSON are canonical JSON documents.
type LearningCurationGeneration struct {
	ID             string  `db:"id" json:"id"`
	WorkflowRunID  string  `db:"workflow_run_id" json:"workflow_run_id,omitempty"`
	AttemptID      string  `db:"attempt_id" json:"attempt_id"`
	PacketDigest   string  `db:"packet_digest" json:"packet_digest"`
	PacketJSON     string  `db:"packet_json" json:"packet_json"`
	OperationsJSON string  `db:"operations_json" json:"operations_json"`
	Status         string  `db:"status" json:"status"`
	CreatedAt      string  `db:"created_at" json:"created_at"`
	CompletedAt    *string `db:"completed_at" json:"completed_at,omitempty"`
}

// LearningEvidenceLink is an atomic curator mutation.
type LearningEvidenceLink struct {
	LearningID string
	EvidenceID string
	Relation   string
}

type LearningProposal struct {
	ID                     string `db:"id" json:"id"`
	GenerationID           string `db:"generation_id" json:"generation_id"`
	Operation              string `db:"operation" json:"operation"`
	LearningID             string `db:"learning_id" json:"learning_id,omitempty"`
	CanonicalLearningID    string `db:"canonical_learning_id" json:"canonical_learning_id,omitempty"`
	Scope                  string `db:"scope" json:"scope,omitempty"`
	ProjectKey             string `db:"project_key" json:"project_key,omitempty"`
	Claim                  string `db:"claim" json:"claim,omitempty"`
	Rationale              string `db:"rationale" json:"rationale,omitempty"`
	Kind                   string `db:"kind" json:"kind,omitempty"`
	EvidenceIDsJSON        string `db:"evidence_ids_json" json:"evidence_ids_json"`
	Reason                 string `db:"reason" json:"reason,omitempty"`
	Status                 string `db:"status" json:"status"`
	Revision               int    `db:"revision" json:"revision"`
	TargetLearningRevision int    `db:"target_learning_revision" json:"target_learning_revision"`
	CreatedAt              string `db:"created_at" json:"created_at"`
	UpdatedAt              string `db:"updated_at" json:"updated_at"`
}

// LearningCurationApply contains only deterministic mutations already
// validated by the service layer.
type LearningCurationApply struct {
	GenerationID   string
	AttemptID      string
	PacketDigest   string
	OperationsJSON string
	Learnings      []Learning
	Links          []LearningEvidenceLink
	Incorporations []LearningIncorporation
	Proposals      []LearningProposal
}

type LearningIncorporation struct {
	ID                   string  `db:"id" json:"id"`
	LearningID           string  `db:"learning_id" json:"learning_id"`
	Destination          string  `db:"destination" json:"destination"`
	Target               string  `db:"target" json:"target,omitempty"`
	Action               string  `db:"action" json:"action,omitempty"`
	Status               string  `db:"status" json:"status"`
	Revision             int     `db:"revision" json:"revision"`
	ImplementationTaskID string  `db:"implementation_task_id" json:"implementation_task_id,omitempty"`
	WorkflowRunID        string  `db:"workflow_run_id" json:"workflow_run_id,omitempty"`
	ReviewTourID         string  `db:"review_tour_id" json:"review_tour_id,omitempty"`
	ReferencesJSON       string  `db:"references_json" json:"references_json"`
	VerificationKind     string  `db:"verification_kind" json:"verification_kind,omitempty"`
	VerificationResult   string  `db:"verification_result" json:"verification_result,omitempty"`
	TargetDigest         string  `db:"target_digest" json:"target_digest,omitempty"`
	VerifiedAt           *string `db:"verified_at" json:"verified_at,omitempty"`
	CreatedAt            string  `db:"created_at" json:"created_at"`
	UpdatedAt            string  `db:"updated_at" json:"updated_at"`
}

type TaskNote struct {
	ID        string `db:"id" json:"id"`
	TaskID    string `db:"task_id" json:"task_id"`
	Body      string `db:"body" json:"body"`
	Source    string `db:"source" json:"source"`
	RemoteID  string `db:"remote_id" json:"remote_id,omitempty"`
	CreatedAt string `db:"created_at" json:"created_at"`
}

// TaskWorktree is the durable worktree associated with a task.
type TaskWorktree struct {
	PrimaryDir string
	Path       string
	Branch     string
	BaseBranch string
}

type Workspace struct {
	ID        int     `db:"id"`
	Name      string  `db:"name"`
	Color     *string `db:"color"`
	SortOrder int     `db:"sort_order"`
}

type ColumnMapping struct {
	ID               int    `db:"id"`
	ColumnName       string `db:"column_name"`
	RemoteStatuses   string `db:"remote_statuses"`
	RemoteTransition string `db:"remote_transition"`
	SortOrder        int    `db:"sort_order"`
}

type SyncLogEntry struct {
	ID        int    `db:"id"`
	TaskID    string `db:"task_id"`
	Action    string `db:"action"`
	Detail    string `db:"detail"`
	CreatedAt string `db:"created_at"`
}

const (
	ExecutionInteractive    = "interactive"
	ExecutionWorkflowAgent  = "workflow_agent"
	ExecutionSwarmConductor = "swarm_conductor"
	ExecutionSwarmWorker    = "swarm_worker"

	ExecutionRunning   = "running"
	ExecutionSucceeded = "succeeded"
	ExecutionFailed    = "failed"
	ExecutionCancelled = "cancelled"
	ExecutionLost      = "lost"

	ActivityWorking = "working"
	ActivityWaiting = "waiting"
	ActivityError   = "error"
	// ActivityBackground is an agent whose turn ended while work it started
	// (a shell, a subagent) still runs and will wake it. It is a live status
	// only: reporting counts the agent's own turns, so no span is recorded.
	ActivityBackground = "background"
)

// Execution is one independently startable and terminable unit of agent work.
type Execution struct {
	ID                string `db:"id"`
	Kind              string `db:"kind"`
	Status            string `db:"status"`
	TaskID            string `db:"task_id"`
	ExecutionTaskID   string `db:"execution_task_id"`
	TaskTitle         string `db:"task_title"`
	WorkflowRunID     string `db:"workflow_run_id"`
	WorkflowAttemptID string `db:"workflow_attempt_id"`
	SwarmID           string `db:"swarm_id"`
	SwarmSubtaskID    string `db:"swarm_subtask_id"`
	AgentSessionID    *int   `db:"agent_session_id"`
	AgentKind         string `db:"agent_kind"`
	Role              string `db:"role"`
	WorkingDir        string `db:"working_dir"`
	ProviderSessionID string `db:"provider_session_id"`
	// Label is the execution's own name (an agent.run step's with.name),
	// "" for the task's title.
	Label string `db:"label"`
	// StartKind is what started it (service.StartKind), "" for an
	// execution from before they were recorded.
	StartKind string `db:"start_kind"`
	// StartHead is the commit checked out where it started, "" outside a
	// git checkout or for an execution from before it was recorded.
	StartHead string `db:"start_head"`
	// SubagentTelemetry is whether the agent tool reports its sub-agents to
	// Legato (subagent_activity), so the execution's totals cover its whole
	// agent tree. See docs/ai/database.md § Sub-agent time.
	SubagentTelemetry bool `db:"subagent_telemetry"`
	// LaunchTier is the tier its agent was launched at, "" for the base
	// launch arguments; ToolVersion its agent tool's version at spawn. Nil
	// when not recorded: an execution from before they were, or a version
	// Legato could not read.
	LaunchTier  *string    `db:"launch_tier"`
	ToolVersion *string    `db:"tool_version"`
	StartedAt   time.Time  `db:"started_at"`
	EndedAt     *time.Time `db:"ended_at"`
}

// ExecutionPeer is a live, routable execution linked to an agent session.
type ExecutionPeer struct {
	ExecutionID  string `db:"execution_id"`
	TaskID       string `db:"task_id"`
	TaskTitle    string `db:"task_title"`
	Kind         string `db:"kind"`
	Role         string `db:"role"`
	Activity     string `db:"activity"`
	WorkingDir   string `db:"working_dir"`
	AgentSession int    `db:"agent_session_id"`
	// Slot is the agent slot of the peer's session; ReadOnly says its
	// execution may only look.
	Slot     string `db:"slot"`
	ReadOnly bool   `db:"read_only"`
}

type ExecutionActivity struct {
	ID          int        `db:"id"`
	ExecutionID string     `db:"execution_id"`
	State       string     `db:"state"`
	StartedAt   time.Time  `db:"started_at"`
	EndedAt     *time.Time `db:"ended_at"`
	WorkingDir  string     `db:"working_dir"`
}

type AgentSession struct {
	ID                int    `db:"id"`
	Account           string `db:"account"`
	TaskID            string `db:"task_id"`
	ExecutionID       string `db:"execution_id"`
	AttributionTaskID string `db:"attribution_task_id"`
	ExecutionKind     string `db:"execution_kind"`
	WorkflowRunID     string `db:"workflow_run_id"`
	// WorkflowAttemptID is the workflow step attempt that started its
	// execution, "" for none.
	WorkflowAttemptID string `db:"workflow_attempt_id"`
	// ExecutionLabel is its execution's own name, "" for none.
	ExecutionLabel string `db:"execution_label"`
	// StartKind is what started its execution, "" when not recorded.
	StartKind string `db:"start_kind"`
	// RunCard* are the card a workflow run is for when the session's task
	// is that run's own (its step's agent, its reviewer): ID, key (its
	// ticket's, else its ID) and title; "" otherwise.
	RunCardTaskID string `db:"run_card_task_id"`
	RunCardKey    string `db:"run_card_key"`
	RunCardTitle  string `db:"run_card_title"`
	// ReeveWaitSince is when its execution's open wait on the Reeve began
	// (RFC 3339), "" when it waits on none.
	ReeveWaitSince string `db:"reeve_wait_since"`
	// ReeveWaitToldAt is when the Reeve was told of that wait (RFC 3339),
	// "" while it has not been.
	ReeveWaitToldAt string `db:"reeve_wait_told_at"`
	// Engram is the engram its execution runs as, "" for none.
	Engram string `db:"engram"`
	// WorkingDir is the directory its execution was started in, "" for a
	// session with no execution.
	WorkingDir string `db:"working_dir"`
	// CloneRepo and CloneBranch are the live job clone at WorkingDir (the
	// repository, and the branch it was made on), "" when it is not one.
	CloneID     int64  `db:"clone_id"`
	CloneRepo   string `db:"clone_repo"`
	CloneBranch string `db:"clone_branch"`
	// OpenItems counts the open operator items of its execution: an agent
	// with any waits on the operator, whatever its activity.
	OpenItems int `db:"open_items"`
	// OpenDoneItems counts those of kind done: an agent saying it
	// finished, which does not wait on the operator.
	OpenDoneItems int `db:"open_done_items"`
	// PlanPending is true for a task's main slot when the task has a
	// Legato plan proposed to the operator or a swarm plan pending.
	PlanPending bool `db:"plan_pending"`
	// WorkStage is its place's stage ("" when none is recorded), with the
	// reason, what set it and since when. See WorkStagePlace.
	WorkStage        string  `db:"work_stage"`
	WorkStageReason  string  `db:"work_stage_reason"`
	WorkStageSource  string  `db:"work_stage_source"`
	WorkStageSince   string  `db:"work_stage_since"`
	TmuxSession      string  `db:"tmux_session"`
	Command          string  `db:"command"`
	AgentKind        string  `db:"agent_kind"`
	Status           string  `db:"status"`
	Activity         string  `db:"activity"`
	Role             string  `db:"role"`
	ParentTaskID     *string `db:"parent_task_id"`
	SubtaskID        *string `db:"subtask_id"`
	StartedAt        string  `db:"started_at"`
	EndedAt          *string `db:"ended_at"`
	ChimeraSessionID *string `db:"chimera_session_id"`
	ChimeraEndpoint  *string `db:"chimera_endpoint"`
	LastEventID      *string `db:"last_event_id"`
	// Sandboxed is true when the agent runs in Legato's sandbox.
	Sandboxed bool `db:"sandboxed"`
	// DockerHostNetwork is true when the agent's containers may use the
	// host's network through its filtered Docker socket.
	DockerHostNetwork bool `db:"docker_host_network"`
	// Slot is the task's agent slot the session runs in: SlotMain, or a
	// named slot such as "reviewer".
	Slot string `db:"slot"`
	// NativeOff is true when the person switched the agent to its terminal
	// on purpose: Legato does not bind it to its native endpoint again on
	// its own.
	NativeOff bool `db:"native_off"`
	// BackgroundJobs is what the agent started that still runs and will
	// wake it; the state is ActivityBackground when its turn ended with any.
	BackgroundJobs BackgroundJobs `db:"background_jobs"`
	// ChimeraSubagents is lifecycle metadata from the ordered mod stream, not transcripts.
	ChimeraSubagents string `db:"chimera_subagents" json:"-"`
	// BackgroundShells are the background shells a mod reported, running
	// and ended, for agents whose own endpoint does not serve them (Chimera).
	BackgroundShells BackgroundShells `db:"background_shells"`
	// HookSource is HookSourcePlugin or HookSourceMod once native state
	// reporting owns the session, "" otherwise.
	HookSource string `db:"hook_source"`
	// HookGate is what a held Stop waits on, for display ("checking
	// codeeval"); "" when none is held. See PairPendingStop.
	HookGate string `db:"hook_gate"`
	// TurnEndedAt is when its turn last ended for good, "" before the
	// first: a Stop its managed hooks blocked does not end one.
	TurnEndedAt string `db:"turn_ended_at"`
	// LastToolAt is its last tool call known, ToolSince since when one runs,
	// "" for none, and ActivityAt when its activity last changed.
	LastToolAt string `db:"last_tool_at"`
	ToolSince  string `db:"tool_since"`
	ActivityAt string `db:"activity_at"`
}

// HookSourcePlugin marks a session whose state Legato's Claude Code plugin
// reports: reports from hook scripts installed by hand are then ignored.
const HookSourcePlugin = "plugin"

// HookSourceMod marks a session whose ordered Chimera mod reports own its
// state, instead of legacy scripts or pane detection.
const HookSourceMod = "mod"

// Kinds of BackgroundJob.
const (
	JobBash     = "bash"
	JobMonitor  = "monitor"
	JobSubagent = "subagent"
	JobCron     = "cron"
)

// BackgroundJob is one thing an agent started that still runs and will wake
// it: a shell, a Monitor, a subagent or a session cron.
type BackgroundJob struct {
	Kind string `json:"kind"`
	// ID is the agent tool's own: a background task's, a subagent's, a cron's.
	ID string `json:"id"`
	// Label says what it is: a shell's description or command, a
	// subagent's description and type, a cron's prompt.
	Label string `json:"label"`
	// Schedule is a cron's, as the agent tool gave it.
	Schedule string `json:"schedule,omitempty"`
	// Parent is the subagent that started the job, "" for the top-level
	// agent (or when the agent tool did not say). A job whose parent is not
	// in the list is the top-level agent's to show.
	Parent string `json:"parent,omitempty"`
	// State is a subagent's: ActivityWorking (its turn runs),
	// ActivityWaiting (on the operator) or ActivityBackground (its turn
	// ended and work it started still runs). "" for other kinds.
	State string `json:"state,omitempty"`
	// StartedAt is when Legato first saw it.
	StartedAt time.Time `json:"started_at"`
}

// States of a BackgroundShell.
const (
	ShellRunning = "running"
	ShellExited  = "exited"
	ShellKilled  = "killed"
)

// BackgroundShell is one shell an agent ran in the background, as its agent
// tool's mod reported it: what it ran, whether it still runs, and its exit
// code once it exited. Its output is not kept here.
type BackgroundShell struct {
	// ID is the agent tool's own job ID.
	ID        string    `json:"id"`
	Command   string    `json:"command"`
	Status    string    `json:"status"`
	ExitCode  *int      `json:"exit_code,omitempty"`
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at,omitzero"`
}

// BackgroundShells is kept as a JSON list.
type BackgroundShells []BackgroundShell

// Scan implements sql.Scanner.
func (b *BackgroundShells) Scan(value any) error {
	var raw []byte
	switch v := value.(type) {
	case nil:
		*b = nil
		return nil
	case string:
		raw = []byte(v)
	case []byte:
		raw = v
	default:
		return fmt.Errorf("background shells: cannot scan %T", value)
	}
	var shells []BackgroundShell
	if err := json.Unmarshal(raw, &shells); err != nil {
		return fmt.Errorf("background shells: %w", err)
	}
	if len(shells) == 0 {
		shells = nil
	}
	*b = shells
	return nil
}

// Value implements driver.Valuer.
func (b BackgroundShells) Value() (driver.Value, error) {
	if len(b) == 0 {
		return "[]", nil
	}
	raw, err := json.Marshal([]BackgroundShell(b))
	return string(raw), err
}

// BackgroundJobs is kept as a JSON list.
type BackgroundJobs []BackgroundJob

// Scan implements sql.Scanner.
func (j *BackgroundJobs) Scan(value any) error {
	var raw []byte
	switch v := value.(type) {
	case nil:
		*j = nil
		return nil
	case string:
		raw = []byte(v)
	case []byte:
		raw = v
	default:
		return fmt.Errorf("background jobs: cannot scan %T", value)
	}
	var jobs []BackgroundJob
	if err := json.Unmarshal(raw, &jobs); err != nil {
		return fmt.Errorf("background jobs: %w", err)
	}
	if len(jobs) == 0 {
		jobs = nil
	}
	*j = jobs
	return nil
}

// Value implements driver.Valuer.
func (j BackgroundJobs) Value() (driver.Value, error) {
	if len(j) == 0 {
		return "[]", nil
	}
	raw, err := json.Marshal([]BackgroundJob(j))
	return string(raw), err
}

// SwarmEvent is a single conductor-bound event written to the swarm_events
// inbox. Events are pulled via `legato swarm inbox <parent-id>`, which marks
// them acked. See SwarmService for the producer side.
type SwarmEvent struct {
	ID           int     `db:"id"`
	ParentTaskID string  `db:"parent_task_id"`
	SubtaskID    *string `db:"subtask_id"`
	Kind         string  `db:"kind"`
	WorkerTitle  string  `db:"worker_title"`
	Payload      string  `db:"payload"`
	CreatedAt    string  `db:"created_at"`
	AckedAt      *string `db:"acked_at"`
}

// PendingPlanEntry is a persisted proposed plan awaiting HITL approval.
type PendingPlanEntry struct {
	ID           int    `db:"id"`
	ParentTaskID string `db:"parent_task_id"`
	PlanPath     string `db:"plan_path"`
	ReplySocket  string `db:"reply_socket"`
	CreatedAt    string `db:"created_at"`
}

// ReviewTour is a per-task review packet header. A task may have multiple
// named tours. Status lifecycle: capturing → ready → reviewed.
type ReviewTour struct {
	ID              string  `db:"id" json:"id"`
	TaskID          string  `db:"task_id" json:"task_id"`
	Name            string  `db:"name" json:"name"`
	Status          string  `db:"status" json:"status"`
	Summary         string  `db:"summary" json:"summary"`
	BaseSHA         string  `db:"base_sha" json:"base_sha"`
	HeadSHA         string  `db:"head_sha" json:"head_sha"`
	RepositoryPath  string  `db:"repository_path" json:"repository_path"`
	LastReviewedSHA string  `db:"last_reviewed_sha" json:"last_reviewed_sha"`
	ReadyAt         *string `db:"ready_at" json:"ready_at,omitempty"`
	CreatedAt       string  `db:"created_at" json:"created_at"`
	UpdatedAt       string  `db:"updated_at" json:"updated_at"`
}

// ReviewStep is one reviewable unit of a tour: a commit, the synthetic dirty
// step, or a file-anchored note. Identity is the generated ID — never the SHA —
// so annotations and transcript survive re-syncs.
type ReviewPass struct {
	ID         string  `db:"id" json:"id"`
	TourID     string  `db:"tour_id" json:"tour_id"`
	Number     int     `db:"number" json:"number"`
	Status     string  `db:"status" json:"status"`
	Summary    string  `db:"summary" json:"summary"`
	Guidance   string  `db:"guidance" json:"guidance"`
	HeadSHA    string  `db:"head_sha" json:"head_sha"`
	ReadyAt    *string `db:"ready_at" json:"ready_at,omitempty"`
	ReviewedAt *string `db:"reviewed_at" json:"reviewed_at,omitempty"`
	CreatedAt  string  `db:"created_at" json:"created_at"`
	UpdatedAt  string  `db:"updated_at" json:"updated_at"`
}

type ReviewPlanRequest struct {
	ID          string   `db:"id" json:"id"`
	TaskID      string   `db:"task_id" json:"task_id"`
	TourID      string   `db:"tour_id" json:"tour_id"`
	PassID      string   `db:"pass_id" json:"pass_id"`
	FindingIDs  []string `db:"-" json:"finding_ids"`
	DeliveredAt *string  `db:"delivered_at" json:"delivered_at,omitempty"`
	CreatedAt   string   `db:"created_at" json:"created_at"`
}

type ReviewFinding struct {
	ID         string  `db:"id" json:"id"`
	TaskID     string  `db:"task_id" json:"task_id"`
	TourID     string  `db:"tour_id" json:"tour_id"`
	PassID     string  `db:"pass_id" json:"pass_id"`
	StepID     string  `db:"step_id" json:"step_id,omitempty"`
	FilePath   string  `db:"file_path" json:"file_path,omitempty"`
	HunkAnchor string  `db:"hunk_anchor" json:"hunk_anchor,omitempty"`
	LineStart  *int    `db:"line_start" json:"line_start,omitempty"`
	LineEnd    *int    `db:"line_end" json:"line_end,omitempty"`
	Body       string  `db:"body" json:"body"`
	Status     string  `db:"status" json:"status"`
	ResolvedAt *string `db:"resolved_at" json:"resolved_at,omitempty"`
	CreatedAt  string  `db:"created_at" json:"created_at"`
	UpdatedAt  string  `db:"updated_at" json:"updated_at"`
}

type ReviewPassPlan struct {
	PassID     string `db:"pass_id" json:"pass_id"`
	PlanID     string `db:"plan_id" json:"plan_id"`
	RevisionID string `db:"revision_id" json:"revision_id"`
	Revision   int    `db:"revision" json:"revision"`
	Title      string `db:"title" json:"title"`
	Markdown   string `db:"markdown" json:"markdown"`
	// Images is the captured revision's image files, as the service encodes
	// them.
	Images string `db:"images" json:"-"`
	// Designs is the designs the Markdown's design blocks embed, pinned to
	// the revision each had at submit, as the service encodes them
	// (LEG-1051); empty when it embeds none.
	Designs   string `db:"designs" json:"-"`
	CreatedAt string `db:"created_at" json:"created_at"`
}

type ReviewStep struct {
	ID        string `db:"id" json:"id"`
	PassID    string `db:"pass_id" json:"pass_id"`
	TaskID    string `db:"task_id" json:"task_id"`
	TourID    string `db:"tour_id" json:"tour_id"`
	Kind      string `db:"kind" json:"kind"` // commit|dirty|note|chapter
	CommitSHA string `db:"commit_sha" json:"commit_sha"`
	Files     string `db:"files" json:"files"` // JSON array of paths
	Title     string `db:"title" json:"title"`
	Narration string `db:"narration" json:"narration"`
	// Images is the image files the narration shows, as the service encodes
	// them: the path the Markdown names and the stored copy's file name.
	Images           string  `db:"images" json:"-"`
	Risk             string  `db:"risk" json:"risk"` // ''|low|medium|high|unsure
	OrderHint        *int    `db:"order_hint" json:"order_hint,omitempty"`
	Seq              int     `db:"seq" json:"seq"`
	SubtaskID        string  `db:"subtask_id" json:"subtask_id"`
	DirtyFingerprint string  `db:"dirty_fingerprint" json:"dirty_fingerprint"`
	ReviewedAt       *string `db:"reviewed_at" json:"reviewed_at,omitempty"`
	OrphanedAt       *string `db:"orphaned_at" json:"orphaned_at,omitempty"`
	CreatedAt        string  `db:"created_at" json:"created_at"`
	UpdatedAt        string  `db:"updated_at" json:"updated_at"`
}

// ReviewHunkNote is a durable annotation attached to hunk content within a
// review step's file diff.
type ReviewHunkNote struct {
	ID         string `db:"id" json:"id"`
	PassID     string `db:"pass_id" json:"pass_id"`
	TaskID     string `db:"task_id" json:"task_id"`
	TourID     string `db:"tour_id" json:"tour_id"`
	StepID     string `db:"step_id" json:"step_id"`
	FilePath   string `db:"file_path" json:"file_path"`
	HunkAnchor string `db:"hunk_anchor" json:"hunk_anchor"`
	LineStart  *int   `db:"line_start" json:"line_start,omitempty"`
	LineEnd    *int   `db:"line_end" json:"line_end,omitempty"`
	LineAnchor string `db:"line_anchor" json:"line_anchor,omitempty"`
	Body       string `db:"body" json:"body"`
	Risk       string `db:"risk" json:"risk,omitempty"`
	OrderHint  *int   `db:"order_hint" json:"order_hint,omitempty"`
	CreatedAt  string `db:"created_at" json:"created_at"`
	UpdatedAt  string `db:"updated_at" json:"updated_at"`
}

// ReviewChapterHunk assigns one base-to-head diff hunk to a chapter step.
type ReviewChapterHunk struct {
	ID         string `db:"id" json:"id"`
	PassID     string `db:"pass_id" json:"pass_id"`
	TaskID     string `db:"task_id" json:"task_id"`
	TourID     string `db:"tour_id" json:"tour_id"`
	StepID     string `db:"step_id" json:"step_id"`
	FilePath   string `db:"file_path" json:"file_path"`
	HunkAnchor string `db:"hunk_anchor" json:"hunk_anchor"`
	Seq        int    `db:"seq" json:"seq"`
	Generated  bool   `db:"generated" json:"generated"`
	CreatedAt  string `db:"created_at" json:"created_at"`
	UpdatedAt  string `db:"updated_at" json:"updated_at"`
}

// ReviewMessage is one Q&A transcript entry attached to a review step.
type ReviewMessage struct {
	ID     int    `db:"id" json:"id"`
	PassID string `db:"pass_id" json:"pass_id"`
	TaskID string `db:"task_id" json:"task_id"`
	TourID string `db:"tour_id" json:"tour_id"`
	StepID string `db:"step_id" json:"step_id"`
	Kind   string `db:"kind" json:"kind"`     // question|answer
	Author string `db:"author" json:"author"` // user|agent
	Body   string `db:"body" json:"body"`
	// Images is the image files the body shows, as the service encodes them.
	Images      string  `db:"images" json:"-"`
	DeliveredAt *string `db:"delivered_at" json:"delivered_at,omitempty"`
	CreatedAt   string  `db:"created_at" json:"created_at"`
	// BriefItemID is the review brief item a question is about (migration
	// 170), "" for a step's own.
	BriefItemID string `db:"brief_item_id" json:"brief_item_id,omitempty"`
}

// Plan is a durable planning artifact attached to a task.
type PlanReviewOrigin struct {
	PlanID       string        `db:"plan_id" json:"plan_id"`
	ReviewPassID string        `db:"review_pass_id" json:"review_pass_id"`
	Finding      ReviewFinding `db:"-" json:"finding"`
	CreatedAt    string        `db:"created_at" json:"created_at"`
}

type Plan struct {
	ID                         string  `db:"id" json:"id"`
	TaskID                     string  `db:"task_id" json:"task_id"`
	Name                       string  `db:"name" json:"name"`
	Title                      string  `db:"title" json:"title"`
	Summary                    string  `db:"summary" json:"summary"`
	Status                     string  `db:"status" json:"status"`
	LatestRevision             int     `db:"latest_revision" json:"latest_revision"`
	ApprovedAt                 *string `db:"approved_at" json:"approved_at,omitempty"`
	RejectedAt                 *string `db:"rejected_at" json:"rejected_at,omitempty"`
	CleanupAfterImplementation bool    `db:"cleanup_after_implementation" json:"cleanup_after_implementation"`
	SourceBundlePath           string  `db:"source_bundle_path" json:"source_bundle_path"`
	CompletedAt                *string `db:"completed_at" json:"completed_at,omitempty"`
	CreatedAt                  string  `db:"created_at" json:"created_at"`
	UpdatedAt                  string  `db:"updated_at" json:"updated_at"`
	// Kind is what the document is: plan, spec, triage or design.
	Kind string `db:"kind" json:"kind"`
	// Approval is required (the plan waits for the operator) or none (its
	// status is published, and it never waits).
	Approval string `db:"approval" json:"approval"`
	// Source is who delivers its verdicts: agent (Legato's plan messages)
	// or workflow (the plan.publish step that published it).
	Source string `db:"source" json:"source"`
	// ExecutionID is the execution whose agent proposed it (its latest
	// revision that came from one), nil for a plan proposed from outside
	// an agent or before plans recorded it.
	ExecutionID *string `db:"execution_id" json:"execution_id,omitempty"`
}

// The kinds of a plan.
const (
	PlanKindPlan   = "plan"
	PlanKindSpec   = "spec"
	PlanKindTriage = "triage"
	PlanKindDesign = "design"
)

// PlanKinds are the kinds a plan may have.
var PlanKinds = []string{PlanKindPlan, PlanKindSpec, PlanKindTriage, PlanKindDesign}

// A plan's approval, and the status of one that needs none.
const (
	PlanApprovalRequired = "required"
	PlanApprovalNone     = "none"
	PlanStatusPublished  = "published"
)

// Who delivers a plan's verdicts.
const (
	PlanSourceAgent    = "agent"
	PlanSourceWorkflow = "workflow"
)

type PlanRevision struct {
	ID           string `db:"id" json:"id"`
	PlanID       string `db:"plan_id" json:"plan_id"`
	Revision     int    `db:"revision" json:"revision"`
	Markdown     string `db:"markdown" json:"markdown"`
	ManifestJSON string `db:"manifest_json" json:"manifest_json"`
	// Images is the image files the Markdown shows, as the service encodes
	// them: the path the Markdown names and the stored copy's file name.
	Images string `db:"images" json:"-"`
	// Designs is the designs the Markdown's design blocks embed, pinned to
	// the revision each had at submit, as the service encodes them
	// (LEG-1051); empty when it embeds none.
	Designs   string `db:"designs" json:"-"`
	CreatedAt string `db:"created_at" json:"created_at"`
	// ExecutionID is the execution whose agent submitted this revision,
	// nil when none did.
	ExecutionID *string `db:"execution_id" json:"execution_id,omitempty"`
}

type PlanQuestion struct {
	ID              string `db:"id" json:"id"`
	PlanID          string `db:"plan_id" json:"plan_id"`
	RevisionID      string `db:"revision_id" json:"revision_id"`
	Key             string `db:"question_key" json:"key"`
	Kind            string `db:"kind" json:"kind"`
	Prompt          string `db:"prompt" json:"prompt"`
	Rationale       string `db:"rationale" json:"rationale"`
	Required        bool   `db:"required" json:"required"`
	OptionsJSON     string `db:"options_json" json:"options_json"`
	RecommendedJSON string `db:"recommended_json" json:"recommended_json"`
	CreatedAt       string `db:"created_at" json:"created_at"`
}

type PlanResponse struct {
	ID         string `db:"id" json:"id"`
	PlanID     string `db:"plan_id" json:"plan_id"`
	RevisionID string `db:"revision_id" json:"revision_id"`
	QuestionID string `db:"question_id" json:"question_id"`
	ValuesJSON string `db:"values_json" json:"values_json"`
	Text       string `db:"text" json:"text"`
	CreatedAt  string `db:"created_at" json:"created_at"`
	UpdatedAt  string `db:"updated_at" json:"updated_at"`
}

type PlanComment struct {
	ID             string  `db:"id" json:"id"`
	PlanID         string  `db:"plan_id" json:"plan_id"`
	RevisionID     string  `db:"revision_id" json:"revision_id"`
	Body           string  `db:"body" json:"body"`
	SelectionStart *int    `db:"selection_start" json:"selection_start,omitempty"`
	SelectionEnd   *int    `db:"selection_end" json:"selection_end,omitempty"`
	SelectedText   string  `db:"selected_text" json:"selected_text"`
	Prefix         string  `db:"prefix" json:"prefix"`
	Suffix         string  `db:"suffix" json:"suffix"`
	SubmittedAt    *string `db:"submitted_at" json:"submitted_at,omitempty"`
	CreatedAt      string  `db:"created_at" json:"created_at"`
	// AuthorKind is operator, agent or critic. A critic's comment is a
	// finding, read-only, never sent as a change request.
	AuthorKind string `db:"author_kind" json:"author_kind"`
	// A critic's finding: its severity (blocking or minor), title, detail,
	// ID in its round, the refinement it came from, its round, and how the
	// author resolved it (open, edited, out_of_scope, ...) with the text
	// that shows it.
	Severity        string `db:"severity" json:"severity,omitempty"`
	Title           string `db:"title" json:"title,omitempty"`
	Detail          string `db:"detail" json:"detail,omitempty"`
	FindingID       string `db:"finding_id" json:"finding_id,omitempty"`
	Origin          string `db:"origin" json:"origin,omitempty"`
	Round           int    `db:"round" json:"round,omitempty"`
	Resolution      string `db:"resolution" json:"resolution,omitempty"`
	ResolutionQuote string `db:"resolution_quote" json:"resolution_quote,omitempty"`
}

// The authors of a plan comment.
const (
	PlanCommentOperator = "operator"
	PlanCommentAgent    = "agent"
	PlanCommentCritic   = "critic"
)

type PlanMessage struct {
	ID         int    `db:"id" json:"id"`
	PlanID     string `db:"plan_id" json:"plan_id"`
	RevisionID string `db:"revision_id" json:"revision_id"`
	ThreadID   string `db:"thread_id" json:"thread_id"`
	Kind       string `db:"kind" json:"kind"`
	Author     string `db:"author" json:"author"`
	Body       string `db:"body" json:"body"`
	// Images is the image files the body shows, as the service encodes them.
	Images      string  `db:"images" json:"-"`
	DeliveredAt *string `db:"delivered_at" json:"delivered_at,omitempty"`
	CreatedAt   string  `db:"created_at" json:"created_at"`
}

type ArtifactClaim struct {
	ArtifactKind   string `db:"artifact_kind" json:"artifact_kind"`
	ArtifactID     string `db:"artifact_id" json:"artifact_id"`
	ClaimantTaskID string `db:"claimant_task_id" json:"claimant_task_id"`
	Generation     int    `db:"generation" json:"generation"`
	ClaimedAt      string `db:"claimed_at" json:"claimed_at"`
	UpdatedAt      string `db:"updated_at" json:"updated_at"`
}

type ArtifactInteraction struct {
	ID              string  `db:"id" json:"id"`
	ArtifactKind    string  `db:"artifact_kind" json:"artifact_kind"`
	ArtifactID      string  `db:"artifact_id" json:"artifact_id"`
	RevisionID      string  `db:"revision_id" json:"revision_id,omitempty"`
	ThreadID        string  `db:"thread_id" json:"thread_id,omitempty"`
	Kind            string  `db:"kind" json:"kind"`
	Body            string  `db:"body" json:"body"`
	ClaimantTaskID  string  `db:"claimant_task_id" json:"claimant_task_id"`
	ClaimGeneration int     `db:"claim_generation" json:"claim_generation"`
	AttemptCount    int     `db:"attempt_count" json:"attempt_count"`
	DeliveredAt     *string `db:"delivered_at" json:"delivered_at,omitempty"`
	AcknowledgedAt  *string `db:"acknowledged_at" json:"acknowledged_at,omitempty"`
	LastError       string  `db:"last_error" json:"last_error,omitempty"`
	CreatedAt       string  `db:"created_at" json:"created_at"`
	UpdatedAt       string  `db:"updated_at" json:"updated_at"`
}

type AttentionItem struct {
	ID                string  `db:"id" json:"id"`
	Producer          string  `db:"producer" json:"producer"`
	SourceKey         string  `db:"source_key" json:"source_key"`
	SourceRevision    string  `db:"source_revision" json:"source_revision"`
	TaskID            string  `db:"task_id" json:"task_id,omitempty"`
	WorkspaceID       *int    `db:"workspace_id" json:"workspace_id,omitempty"`
	Title             string  `db:"title" json:"title"`
	Reason            string  `db:"reason" json:"reason"`
	Detail            string  `db:"detail" json:"detail,omitempty"`
	Category          string  `db:"category" json:"category"`
	Urgency           string  `db:"urgency" json:"urgency"`
	SignalKind        string  `db:"signal_kind" json:"signal_kind"`
	NavigationJSON    string  `db:"navigation_json" json:"-"`
	ActionsJSON       string  `db:"actions_json" json:"-"`
	Status            string  `db:"status" json:"status"`
	DismissedRevision string  `db:"dismissed_revision" json:"dismissed_revision,omitempty"`
	CreatedAt         string  `db:"created_at" json:"created_at"`
	UpdatedAt         string  `db:"updated_at" json:"updated_at"`
	ResolvedAt        *string `db:"resolved_at" json:"resolved_at,omitempty"`
}

// Subtask represents a swarm sub-task: a unit of work parented to a task,
// owned by one worker agent, scoped to a set of file globs.
//
// Lifecycle: queued → dispatched → in_progress → reporting → done | cancelled.
// BuilderAgentID/ReviewerAgentID are kept (under their original column names)
// for migration compatibility — v1 only uses BuilderAgentID, repurposed as the
// single worker_agent_id slot.
type Subtask struct {
	ID              string  `db:"id"`
	ParentTaskID    string  `db:"parent_task_id"`
	Title           string  `db:"title"`
	Description     string  `db:"description"`
	Prompt          string  `db:"prompt"`
	ScopeGlobs      string  `db:"scope_globs"`
	Role            string  `db:"role"`
	AgentKind       string  `db:"agent_kind"`
	Tier            string  `db:"tier"`
	Status          string  `db:"status"`
	StepIndex       int     `db:"step_index"`
	BuilderAgentID  *int    `db:"builder_agent_id"`
	ReviewerAgentID *int    `db:"reviewer_agent_id"`
	CreatedAt       string  `db:"created_at"`
	DispatchedAt    *string `db:"dispatched_at"`
	StartedAt       *string `db:"started_at"`
	CompletedAt     *string `db:"completed_at"`
}
