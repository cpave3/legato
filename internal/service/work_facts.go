package service

import "time"

// Facts (LEG-739): everything Legato knows of one work item, read in one
// go through its links (work_links.go), each fact with the time its source
// was read, and what it waits for (work_conditions_read.go). A fact copies what another part of Legato says (a pull
// request's verdict, a loop's phase, a step's status, an agent's glance)
// and judges nothing: Derive (work_state.go) alone says what state the
// item is in. They are read by work_facts_read.go.

// WorkFacts is one work item's facts. Every time is UTC.
type WorkFacts struct {
	TaskID string `json:"task_id"`
	// ReadAt is when the store was read: each fact without a source of its
	// own has it too.
	ReadAt  time.Time       `json:"read_at"`
	Card    WorkCardFact    `json:"card"`
	Ticket  *WorkTicketFact `json:"ticket,omitempty"`
	PRs     []WorkPRFact    `json:"prs,omitempty"`
	Loops   []WorkLoopFact  `json:"loops,omitempty"`
	Runs    []WorkRunFact   `json:"runs,omitempty"`
	Agents  []WorkAgentFact `json:"agents,omitempty"`
	Plans   []WorkPlanFact  `json:"plans,omitempty"`
	Briefs  []WorkBriefFact `json:"briefs,omitempty"`
	Queue   []WorkQueueFact `json:"queue,omitempty"`
	Asks    []WorkAskFact   `json:"asks,omitempty"`
	Away    *WorkAwayFact   `json:"away,omitempty"`
	Handoff *WorkHandFact   `json:"handoff,omitempty"`
	// Waits are what Legato records the item's threads wait for before they
	// start or go on.
	Waits []WorkWaitFact `json:"waits,omitempty"`
	// Conditions are what the item waits for, as its facts and the
	// declarations have it, met ones too; none for a card away on a worker,
	// whose worker says. Cycle says in words the loop of conditions the item
	// is in, "" for none.
	Conditions []WorkConditionFact `json:"conditions,omitempty"`
	Cycle      string              `json:"cycle,omitempty"`
	// StallActs are what was done about its stalls, oldest first; StalledBy
	// the stall it was kept with, "" for none; Behind the names of the sources
	// past their budgets. Limits are the configured thresholds.
	StallActs []WorkStallActFact `json:"stall_acts,omitempty"`
	StalledBy string             `json:"stalled_by,omitempty"`
	Behind    []string           `json:"behind,omitempty"`
	Limits    WorkLimits         `json:"limits,omitzero"`
	// Operator is the operator's login on GitHub, "" while it is not known;
	// Open the decisions the item had when it was last worked out; Frees how
	// many items wait for it; Park that the operator parked it, nil for not.
	Operator string         `json:"operator,omitempty"`
	Open     []WorkOpenFact `json:"open,omitempty"`
	Frees    int            `json:"frees,omitempty"`
	Park     *WorkParkFact  `json:"park,omitempty"`
}

// WorkParkFact is that the operator parked the item: why, and when.
type WorkParkFact struct {
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
	// PRs are its open pull requests then, each at its head.
	PRs []string `json:"prs,omitempty"`
}

// WorkLimits are the thresholds that are configured: what every threshold is
// multiplied by (work.stall_multiplier, 1 for 0) and the review pass timeout
// (45 minutes for 0).
type WorkLimits struct {
	Multiplier  float64       `json:"multiplier,omitempty"`
	PassTimeout time.Duration `json:"pass_timeout,omitempty"`
}

// WorkStallActFact is something done about a stall (store.WorkStallTry,
// store.WorkStallNudge).
type WorkStallActFact struct {
	Key  string    `json:"key"`
	Kind string    `json:"kind"`
	Act  string    `json:"act,omitempty"`
	By   string    `json:"by,omitempty"`
	At   time.Time `json:"at"`
	// MovedAt is when the stall's thread had last moved then.
	MovedAt time.Time `json:"moved_at,omitzero"`
}

// WorkCardFact is the card itself.
type WorkCardFact struct {
	Key       string `json:"key"`
	Title     string `json:"title,omitempty"`
	Column    string `json:"column,omitempty"`
	Ephemeral bool   `json:"ephemeral,omitempty"`
	// Done says the card is in the Done column, EnteredAt when it came into
	// the column it is in.
	Done      bool      `json:"done,omitempty"`
	EnteredAt time.Time `json:"entered_at,omitzero"`
	ReadAt    time.Time `json:"read_at"`
}

// WorkTicketFact is the ticket the card came from, as last synced; ReadAt
// is zero when no sync has been recorded.
type WorkTicketFact struct {
	Provider string `json:"provider"`
	Key      string `json:"key"`
	// BlockedBy are the keys of the open tickets it waits for.
	BlockedBy []string  `json:"blocked_by,omitempty"`
	ReadAt    time.Time `json:"read_at,omitzero"`
}

// WorkPRFact is a pull request of the item, as the one cache has it.
type WorkPRFact struct {
	Repo   string `json:"repo"`
	Number int    `json:"number"`
	Title  string `json:"title,omitempty"`
	URL    string `json:"url,omitempty"`
	// State is open, closed or merged.
	State      string `json:"state"`
	Draft      bool   `json:"draft,omitempty"`
	Head       string `json:"head,omitempty"`
	HeadBranch string `json:"head_branch,omitempty"`
	BaseBranch string `json:"base_branch,omitempty"`
	// Verdict is PRStatus.Verdict; Stale says the branch was pushed to
	// since the read.
	Verdict           PRVerdict `json:"verdict"`
	Stale             bool      `json:"stale,omitempty"`
	RequiredApprovals int       `json:"required_approvals,omitempty"`
	ApprovedAtHead    bool      `json:"approved_at_head,omitempty"`
	// Failing are the checks of its head that fail, FailingOnBase those that
	// fail on its base too; MergeState is GitHub's word for whether it merges
	// all the same.
	Failing       []string `json:"failing,omitempty"`
	FailingOnBase []string `json:"failing_on_base,omitempty"`
	MergeState    string   `json:"merge_state,omitempty"`
	// Running are the check runs of its head under way.
	Running []WorkCheckFact `json:"running,omitempty"`
	// Author opened it, and ApprovedBy are whose approval stands at the
	// head.
	Author     string   `json:"author,omitempty"`
	ApprovedBy []string `json:"approved_by,omitempty"`
	// ByApp says one of Legato's GitHub Apps opened it. AutoMerge and
	// InMergeQueue say GitHub merges it by itself.
	ByApp        bool `json:"by_app,omitempty"`
	AutoMerge    bool `json:"auto_merge,omitempty"`
	InMergeQueue bool `json:"in_merge_queue,omitempty"`
	// Frees is how many items wait for its merge.
	Frees int `json:"frees,omitempty"`
	// ReadAt is when GitHub was read, zero before it was; ChangedAt when a
	// read last differed.
	ReadAt    time.Time `json:"read_at,omitzero"`
	ChangedAt time.Time `json:"changed_at,omitzero"`
}

// WorkCheckFact is a check run under way. Usual is the median of what its
// last runs took, 0 when that is not known.
type WorkCheckFact struct {
	Name      string        `json:"name"`
	StartedAt time.Time     `json:"started_at"`
	Usual     time.Duration `json:"usual,omitempty"`
}

// WorkLoopFact is a review loop of the item, or one that reviews its pull
// requests; Owner is the card the loop belongs to ("" for none).
type WorkLoopFact struct {
	ID    string `json:"id"`
	Owner string `json:"owner,omitempty"`
	Repo  string `json:"repo"`
	// Open says its record is; Outcome how a closed one ended.
	Open    bool   `json:"open"`
	Phase   string `json:"phase"`
	Outcome string `json:"outcome,omitempty"`
	Reason  string `json:"reason,omitempty"`
	// Approved says a clean pass was confirmed at GitHub's heads, and no
	// push has sent the loop back to review since.
	Approved bool `json:"approved,omitempty"`
	// AgentAuthor says an agent wrote its pull requests: its clean pass is
	// an approval, never one withheld from an outsider.
	AgentAuthor bool   `json:"agent_author,omitempty"`
	AuthorTask  string `json:"author_task,omitempty"`
	HostTask    string `json:"host_task,omitempty"`
	// ReviewerTask is the card whose reviewer slot the loop's reviewer runs
	// in, when it is not HostTask (LEG-774).
	ReviewerTask string          `json:"reviewer_task,omitempty"`
	RunID        string          `json:"run_id,omitempty"`
	HandoffID    string          `json:"handoff_id,omitempty"`
	Pass         int             `json:"pass,omitempty"`
	MaxPasses    int             `json:"max_passes,omitempty"`
	Stewarding   bool            `json:"stewarding,omitempty"`
	Held         bool            `json:"held,omitempty"`
	LastWake     string          `json:"last_wake,omitempty"`
	HumanGate    string          `json:"human_gate,omitempty"`
	AuthorAway   string          `json:"author_away,omitempty"`
	LastWakeAt   time.Time       `json:"last_wake_at,omitzero"`
	CreatedAt    time.Time       `json:"created_at,omitzero"`
	ConfirmedAt  time.Time       `json:"confirmed_at,omitzero"`
	ClosedAt     time.Time       `json:"closed_at,omitzero"`
	Layers       []WorkLayerFact `json:"layers,omitempty"`
	Passes       []WorkPassFact  `json:"passes,omitempty"`
	// ApprovalStands says the approval of its clean pass does, stuck since or
	// not.
	ApprovalStands bool `json:"approval_stands,omitempty"`
	// WaitingOn is what it waits on before its next pass
	// (ReviewWaitingOn...), since WaitingSince. SlotFreeSince is since when a
	// reviewer slot is free for a pass that waits for one, zero while none is.
	WaitingOn     string    `json:"waiting_on,omitempty"`
	WaitingSince  time.Time `json:"waiting_since,omitzero"`
	SlotFreeSince time.Time `json:"slot_free_since,omitzero"`
	// AwaySince is since when its author could not be told. DeliveredPass is
	// the last pass it was told of; of the items it must answer, Answered are
	// and OpenAnswers are not. Told are the failing checks it was told of.
	AwaySince     time.Time       `json:"away_since,omitzero"`
	DeliveredPass int             `json:"delivered_pass,omitempty"`
	Answered      int             `json:"answered,omitempty"`
	OpenAnswers   int             `json:"open_answers,omitempty"`
	Told          []WorkToldFact  `json:"told,omitempty"`
	Author        *WorkAuthorFact `json:"author,omitempty"`
	ReadAt        time.Time       `json:"read_at"`
}

// WorkToldFact is a failing check of a pull request, at a head, that the
// loop's author was told of, since when it stood.
type WorkToldFact struct {
	PR    int       `json:"pr"`
	Head  string    `json:"head"`
	Since time.Time `json:"since"`
}

// What an agent that something waits on is.
const (
	WorkAgentRunning     = "running"
	WorkAgentInterrupted = "interrupted"
	WorkAgentGone        = "gone"
)

// WorkToolFact is what an agent's tool calls say of its progress: the last
// known, since when one runs, and what its held stop waits on. NoStarts says
// nothing tells since when a call runs.
type WorkToolFact struct {
	LastToolAt time.Time `json:"last_tool_at,omitzero"`
	ToolSince  time.Time `json:"tool_since,omitzero"`
	Gate       string    `json:"gate,omitempty"`
	NoStarts   bool      `json:"no_starts,omitempty"`
}

// WorkAuthorFact is the agent author of a loop; nil for a person. Waits says
// it waits for the Reeve or the operator.
type WorkAuthorFact struct {
	TaskID      string    `json:"task_id"`
	ExecutionID string    `json:"execution_id,omitempty"`
	State       string    `json:"state"`
	Activity    string    `json:"activity,omitempty"`
	ActivityAt  time.Time `json:"activity_at,omitzero"`
	WorkToolFact
	Waits bool `json:"waits,omitempty"`
}

// WorkLayerFact is a pull request of a loop, as the loop's record has it.
type WorkLayerFact struct {
	Number int    `json:"number"`
	State  string `json:"state,omitempty"`
	// CleanHead is the head the loop approved.
	CleanHead  string `json:"clean_head,omitempty"`
	PinnedHead string `json:"pinned_head,omitempty"`
	AuthorTask string `json:"author_task,omitempty"`
	// Task is the card the pull request is of, and Approved that CleanHead is
	// the head it is at; both read for one item's page alone (Show).
	Task     string `json:"task,omitempty"`
	Approved bool   `json:"approved,omitempty"`
}

// WorkPassFact is a pass of a loop. Line is what it said in one line, read
// for one item's page alone (Show).
type WorkPassFact struct {
	Pass      int       `json:"pass"`
	State     string    `json:"state"`
	Verdict   string    `json:"verdict,omitempty"`
	Reason    string    `json:"reason,omitempty"`
	Line      string    `json:"line,omitempty"`
	StartedAt time.Time `json:"started_at,omitzero"`
	EndedAt   time.Time `json:"ended_at,omitzero"`
	// Posted is what it posted of each layer: at which head, and as what.
	Posted []WorkPinFact `json:"posted,omitempty"`
}

// WorkPinFact is a pass's review of one layer: the head it pinned and the
// event it stands as on GitHub (APPROVE, COMMENT, kept; "" before it posted).
type WorkPinFact struct {
	PR    int    `json:"pr"`
	Head  string `json:"head"`
	Event string `json:"event,omitempty"`
}

// WorkRunFact is a workflow run of the item. Live says it has not ended;
// Steps are then those under way or stopped, and ProgressAt when a step of
// it last started or ended.
type WorkRunFact struct {
	ID          string         `json:"id"`
	Workflow    string         `json:"workflow"`
	Title       string         `json:"title,omitempty"`
	Status      string         `json:"status"`
	Live        bool           `json:"live,omitempty"`
	CurrentStep string         `json:"current_step,omitempty"`
	ParentRunID string         `json:"parent_run_id,omitempty"`
	Error       string         `json:"error,omitempty"`
	CreatedAt   time.Time      `json:"created_at,omitzero"`
	CompletedAt time.Time      `json:"completed_at,omitzero"`
	ProgressAt  time.Time      `json:"progress_at,omitzero"`
	Steps       []WorkStepFact `json:"steps,omitempty"`
	ReadAt      time.Time      `json:"read_at"`
}

// WorkStepFact is a step of a live run.
type WorkStepFact struct {
	Path   string `json:"path"`
	Title  string `json:"title,omitempty"`
	Type   string `json:"type"`
	Status string `json:"status"`
	// Mode is what a review wait waits for (ReviewWaitMode...).
	Mode  string `json:"mode,omitempty"`
	Error string `json:"error,omitempty"`
	// Moot says the step's pull request no longer needs it (LEG-733);
	// WaitsForAgent that a manual step waits for a running agent to end.
	Moot          bool   `json:"moot,omitempty"`
	WaitsForAgent bool   `json:"waits_for_agent,omitempty"`
	ErrorCode     string `json:"error_code,omitempty"`
	// Attempt is the attempt a step that waits for its agent is at, Agent
	// that agent; EndsOnEnd says it waits only for the agent to end.
	Attempt   string             `json:"attempt,omitempty"`
	Agent     *WorkStepAgentFact `json:"agent,omitempty"`
	EndsOnEnd bool               `json:"ends_on_end,omitempty"`
	// PR is the pull request a step waits to merge (owner/name#12); OnLoop
	// says it waits on its run's review loop.
	PR        string    `json:"pr,omitempty"`
	OnLoop    bool      `json:"on_loop,omitempty"`
	StartedAt time.Time `json:"started_at,omitzero"`
	EndedAt   time.Time `json:"ended_at,omitzero"`
}

// WorkStepAgentFact is the agent a step waits for, in a state
// (WorkAgent...), doing what it does since Since.
type WorkStepAgentFact struct {
	TaskID      string    `json:"task_id"`
	Slot        string    `json:"slot,omitempty"`
	ExecutionID string    `json:"execution_id,omitempty"`
	State       string    `json:"state"`
	Activity    string    `json:"activity,omitempty"`
	Since       time.Time `json:"since,omitzero"`
	// Unreported says it has reported no activity yet; LastToolAt is its last
	// tool call known.
	Unreported bool      `json:"unreported,omitempty"`
	LastToolAt time.Time `json:"last_tool_at,omitzero"`
}

// WorkAgentFact is an agent of the item, running or interrupted.
type WorkAgentFact struct {
	ExecutionID string    `json:"execution_id"`
	TaskID      string    `json:"task_id"`
	Slot        string    `json:"slot,omitempty"`
	Kind        string    `json:"kind,omitempty"`
	Status      string    `json:"status"`
	Activity    string    `json:"activity,omitempty"`
	Glance      string    `json:"glance,omitempty"`
	Stage       string    `json:"stage,omitempty"`
	StageReason string    `json:"stage_reason,omitempty"`
	StageSince  time.Time `json:"stage_since,omitzero"`
	// ActivityAt is when its activity last changed.
	ActivityAt time.Time `json:"activity_at,omitzero"`
	// Held is how many messages wait since its session was stopped from its
	// terminal, until the operator writes to it.
	Held int `json:"held,omitempty"`
	WorkToolFact
	StartKind string    `json:"start_kind,omitempty"`
	RunID     string    `json:"run_id,omitempty"`
	StartedAt time.Time `json:"started_at,omitzero"`
	ReadAt    time.Time `json:"read_at"`
}

// WorkPlanFact is a plan of the item's card, a swarm's pending one among
// them (Swarm), or a design of the card (Design, LEG-768: a canvas that waits
// for a verdict as a plan does; its ID is "design:<design ID>"). ExecutionID
// is the agent that waits for its verdict: its task's own, in the main slot,
// as plan_pending has it.
type WorkPlanFact struct {
	ID          string `json:"id"`
	ExecutionID string `json:"execution_id,omitempty"`
	Title       string `json:"title,omitempty"`
	Status      string `json:"status"`
	Revision    int    `json:"revision,omitempty"`
	Swarm       bool   `json:"swarm,omitempty"`
	Design      bool   `json:"design,omitempty"`
	// Gated says a waiting workflow gate names it (LEG-780): the gate is
	// its decision, so it is not offered as one of its own.
	Gated     bool      `json:"gated,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitzero"`
	ReadAt    time.Time `json:"read_at"`
}

// WorkBriefFact is a review brief. Pending counts its items that the
// operator has not worked through (briefPending), of a loop's newest ready
// brief; HoldsGate says its loop's human gate waits on them: briefHoldsGate,
// or a step of its run that waits for the brief. Dismissed says the operator
// took it out of the review queue.
type WorkBriefFact struct {
	ID        string `json:"id"`
	LoopID    string `json:"loop_id"`
	Revision  int    `json:"revision"`
	State     string `json:"state"`
	Pending   int    `json:"pending,omitempty"`
	HoldsGate bool   `json:"holds_gate,omitempty"`
	Dismissed bool   `json:"dismissed,omitempty"`
	// Current says nothing replaced it: the newest of its loop, whose pull
	// requests no newer loop holds; for one item\'s page alone (Show).
	Current bool      `json:"current,omitempty"`
	EndedAt time.Time `json:"ended_at,omitzero"`
	ReadAt  time.Time `json:"read_at"`
}

// WorkQueueFact is an entry of the review queue: a ready tour with chapters
// to review, or a brief (ReviewQueueTour, ReviewQueueBrief).
type WorkQueueFact struct {
	Kind    string    `json:"kind"`
	ID      string    `json:"id"`
	Pending int       `json:"pending"`
	ReadyAt time.Time `json:"ready_at,omitzero"`
	ReadAt  time.Time `json:"read_at"`
}

// The kinds of ask: a pending approval, an open operator item.
const (
	WorkAskApproval     = "approval"
	WorkAskOperatorItem = "operator_item"
)

// WorkAskFact is something asked of the operator. Source is an approval's
// (ApprovalSource...), or an operator item's kind (question, action, done,
// other).
type WorkAskFact struct {
	Kind        string    `json:"kind"`
	ID          string    `json:"id"`
	Source      string    `json:"source"`
	Title       string    `json:"title"`
	ExecutionID string    `json:"execution_id,omitempty"`
	CreatedAt   time.Time `json:"created_at,omitzero"`
	ReadAt      time.Time `json:"read_at"`
}

// WorkerWork is the state a worker derived for a handed-off card, as its
// summary rows carry it (HandoffSummary.Work): AsOf when it worked that out,
// Behind what it rests on that is past its budget there.
type WorkerWork struct {
	WorkState
	Behind []string  `json:"behind,omitempty"`
	AsOf   time.Time `json:"as_of"`
}

// WorkAwayFact is the card's open handoff to a worker, on its main: the
// handoff's state (sending, away), the worker's last summary as the board
// words it (View, AwayTask.View), and the state the worker derived, nil
// from a worker that sends none, or has lost the card. ReadAt is when the
// worker was last heard.
type WorkAwayFact struct {
	HandoffID string `json:"handoff_id"`
	Worker    string `json:"worker,omitempty"`
	WorkerID  string `json:"worker_id"`
	State     string `json:"state"`
	View      string `json:"view,omitempty"`
	// Ended is done, failed or lost (AwayViewDone and so on), as last known,
	// whether or not its worker is reached now; "" while the worker has it.
	Ended string `json:"ended,omitempty"`
	// Why is the failure of one it failed, or how one was lost.
	Why    string      `json:"why,omitempty"`
	Work   *WorkerWork `json:"work,omitempty"`
	ReadAt time.Time   `json:"read_at,omitzero"`
}

// WorkHandFact is a card handed to this worker, whose handoff is open.
type WorkHandFact struct {
	HandoffID string    `json:"handoff_id"`
	Main      string    `json:"main,omitempty"`
	State     string    `json:"state"`
	Failure   string    `json:"failure,omitempty"`
	CreatedAt time.Time `json:"created_at,omitzero"`
	ReadAt    time.Time `json:"read_at"`
}

// Why a thread waits to start or go on.
const (
	// WorkWaitReviewerSlot is a pass that waits for a slot of
	// review_passes.max_concurrent.
	WorkWaitReviewerSlot = "reviewer_slot"
	// WorkWaitSwarmSlot is a swarm worker whose dispatch was deferred at
	// swarm.max_concurrent_agents, WorkWaitSwarmStep one deferred until the
	// swarm's step is active.
	WorkWaitSwarmSlot = "swarm_slot"
	WorkWaitSwarmStep = "swarm_step"
	// WorkWaitHandoffStart is a handoff this worker accepted and whose agent
	// it has not started.
	WorkWaitHandoffStart = "handoff_start"
	// WorkWaitReeve is an agent that asked the Reeve and has no answer.
	WorkWaitReeve = "reeve_answer"
	// WorkWaitHookGate is a step whose agent signalled and whose managed
	// stop hooks have not let its turn end.
	WorkWaitHookGate = "hook_gate"
	// WorkWaitAuthor is a loop whose author cannot be told anything.
	WorkWaitAuthor = "author_away"
	// WorkWaitStep is a step that waits on its service (Detail, its type).
	WorkWaitStep = "step"
)

// WorkWaitFact is a wait Legato records, copied, not judged: Thread names
// what waits (a loop, step, execution, subtask or handoff).
type WorkWaitFact struct {
	Reason string    `json:"reason"`
	Thread string    `json:"thread"`
	Detail string    `json:"detail,omitempty"`
	Since  time.Time `json:"since,omitzero"`
	ReadAt time.Time `json:"read_at"`
}

// WorkConditionFact is something the item waits for, with what is known of
// its target (work_predicates.go).
type WorkConditionFact struct {
	// ID is a declared one's, 0 for one worked out from the facts.
	ID         int64  `json:"id,omitempty"`
	Predicate  string `json:"predicate"`
	Target     string `json:"target"`
	Label      string `json:"label"`
	Source     string `json:"source"`
	DeclaredBy string `json:"declared_by,omitempty"`
	Reason     string `json:"reason,omitempty"`
	// On is the one pull request of the item that waits (WorkPRID), "" for
	// the whole item.
	On string `json:"on,omitempty"`
	// OfTask is the card the target is of, OfKey its key; "" for none.
	OfTask string `json:"of_task,omitempty"`
	OfKey  string `json:"of_key,omitempty"`
	// Last is the answer it had when the item was last worked out, "" for
	// none.
	Last  string         `json:"last,omitempty"`
	Known WorkTargetFact `json:"known"`
}

// WorkTargetFact is what is known of a condition's target.
type WorkTargetFact struct {
	// State is open or closed of a ticket, a pull request's, an item's, or
	// the verdict's of one that waits for a review; "" when it is not known.
	State string `json:"state,omitempty"`
	// Contains says the instance of running runs a commit that contains the
	// target's merges, nil when that is not known.
	Contains *bool `json:"contains,omitempty"`
	// Behind says its source is past its budget.
	Behind bool `json:"behind,omitempty"`
}

// The sources facts come from.
const (
	WorkSourceGitHub  = "github"
	WorkSourceAgents  = "agents"
	WorkSourceRuns    = "runs"
	WorkSourceTickets = "tickets"
	WorkSourceWorker  = "worker"
)

// WorkSourceBudgets is how old a source's read may be before its facts are
// behind, at least (WorkBudgets).
var WorkSourceBudgets = map[string]time.Duration{
	WorkSourceGitHub: 10 * time.Minute, WorkSourceAgents: time.Minute, WorkSourceRuns: time.Minute,
	WorkSourceTickets: 15 * time.Minute, WorkSourceWorker: time.Minute,
}

// WorkSource is when a source was read; Behind says that is past its
// budget, or that it never was. Of is the provider of tickets, or a
// worker's instance.
type WorkSource struct {
	Name   string    `json:"name"`
	Of     string    `json:"of,omitempty"`
	ReadAt time.Time `json:"read_at,omitzero"`
	Behind bool      `json:"behind,omitempty"`
}

// WorkBudgets are the budgets of the sources Legato reads again on a
// schedule of its own, so that one that is read on time is never behind. The
// zero value is WorkSourceBudgets.
type WorkBudgets struct {
	GitHub time.Duration
	// Tickets are by provider.
	Tickets map[string]time.Duration
}

// workReadTakes is how long a read that is due may take to be kept.
const workReadTakes = time.Minute

// NewWorkBudgets are the budgets of a Legato that reads a settled pull
// request again after prs (github.resolved_poll_interval_seconds), and each
// provider's tickets after tickets (its sync interval). Each is looked for on
// a tick, so a read may be as old as both: PR tracking's is a minute, and the
// ticket sync's no more than the provider's own interval.
func NewWorkBudgets(prs time.Duration, tickets map[string]time.Duration) WorkBudgets {
	b := WorkBudgets{GitHub: prs + prStatusDueEvery + workReadTakes, Tickets: map[string]time.Duration{}}
	for provider, interval := range tickets {
		b.Tickets[provider] = 2*interval + workReadTakes
	}
	return b
}

func (b WorkBudgets) of(name, of string) time.Duration {
	switch name {
	case WorkSourceGitHub:
		return max(WorkSourceBudgets[name], b.GitHub)
	case WorkSourceTickets:
		return max(WorkSourceBudgets[name], b.Tickets[of])
	}
	return WorkSourceBudgets[name]
}

func (b WorkBudgets) source(name, of string, readAt, now time.Time) WorkSource {
	return WorkSource{Name: name, Of: of, ReadAt: readAt, Behind: now.Sub(readAt) > b.of(name, of)}
}

// Sources are the sources the facts rest on at now. GitHub's read is the
// oldest of the open pull requests'.
func (f *WorkFacts) Sources(now time.Time, b WorkBudgets) []WorkSource {
	out := []WorkSource{b.source(WorkSourceAgents, "", f.ReadAt, now), b.source(WorkSourceRuns, "", f.ReadAt, now)}
	return append(out, f.outside(now, b)...)
}

// outside are those not read with the facts.
func (f *WorkFacts) outside(now time.Time, b WorkBudgets) []WorkSource {
	var out []WorkSource
	var oldest *time.Time
	for i := range f.PRs {
		if pr := &f.PRs[i]; pr.open() && (oldest == nil || pr.ReadAt.Before(*oldest)) {
			oldest = &pr.ReadAt
		}
	}
	if oldest != nil {
		out = append(out, b.source(WorkSourceGitHub, "", *oldest, now))
	}
	if f.Ticket != nil && !f.Ticket.ReadAt.IsZero() {
		out = append(out, b.source(WorkSourceTickets, f.Ticket.Provider, f.Ticket.ReadAt, now))
	}
	if f.Away != nil {
		out = append(out, f.Away.source(now, b))
	}
	return out
}

// source is the worker the card is away on, behind as well while it is not
// reached, or the state it derived rests on a source behind there.
func (a *WorkAwayFact) source(now time.Time, b WorkBudgets) WorkSource {
	worker := b.source(WorkSourceWorker, a.WorkerID, a.ReadAt, now)
	worker.Behind = worker.Behind || a.View == AwayViewUnreachable || a.View == AwayViewNotAccepted || (a.Work != nil && len(a.Work.Behind) > 0)
	return worker
}

// behindSources are the names of the sources past their budgets.
func behindSources(sources []WorkSource) []string {
	out := []string{}
	for _, s := range sources {
		if s.Behind {
			out = append(out, s.Name)
		}
	}
	return out
}
