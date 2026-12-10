package events

import (
	"sync"
	"time"
)

type EventType int

const (
	EventCardMoved EventType = iota
	EventCardUpdated
	// EventCardsRefreshed: cards changed, or where their work is. Payload:
	// CardsPayload; none, or one with no list, when any may have, and one
	// with an empty list when none did.
	EventCardsRefreshed
	EventSyncStarted
	EventSyncCompleted
	EventSyncFailed
	EventAgentStarted
	EventAgentCompleted
	EventAgentActivityChanged
	EventSyncError
	EventTransitionFailed
	EventAuthFailed
	EventRateLimited
	// EventPRStatusUpdated: where pull requests stand was read and differs,
	// or a task's link to one changed. Payload: PRStatusUpdatedPayload; none
	// when the publisher cannot say which.
	EventPRStatusUpdated
	EventAgentDied
	EventAgentChimeraDiscovered
	EventSwarmChanged
	EventPlanProposed
	EventReviewChanged
	EventPlanChanged
	EventWorkflowChanged
	EventWorkflowTriggerChanged
	EventAttentionChanged
	EventLearningChanged
	EventAgentUIChanged
	EventApprovalChanged
	// EventDelegationChanged: an integration's delegation to a task was
	// made, delivered, failed or answered. Payload: the task ID.
	EventDelegationChanged
	// EventUpdateChanged: where this Legato's updates stand changed (a
	// check, a new mode, an install). No payload.
	EventUpdateChanged
	// EventHandoffChanged: a task handed to this worker by a main instance
	// was accepted or changed state (pending, in progress, done, failed).
	// Payload: the worker's task ID.
	EventHandoffChanged
	// EventSettingsChanged: a setting kept in the database changed. No
	// payload.
	EventSettingsChanged
	// EventReeveSpoke: a line the Reeve said was made, sent to the
	// listening device, playing or played, failed or dropped. Payload:
	// ReeveSpokePayload.
	EventReeveSpoke
	// EventMQTTInvalidated asks the publisher to reread shared state after
	// another host process changed it. It carries no source content.
	EventMQTTInvalidated
	// EventServerThemeChanged follows a committed server preference change.
	EventServerThemeChanged
	// EventServerThemeInvalidated is a content-free cross-process refresh,
	// kept distinct so IPC never echoes the same change indefinitely.
	EventServerThemeInvalidated
	// EventScopeChanged: an origin's Scope pins or subscription changed (a
	// batch sent, a pin delivered, resolved, reopened or withdrawn).
	// Payload: ScopeChangedPayload.
	EventScopeChanged
	// EventPRChangesRequested: a new review requesting changes on a pull
	// request a task owns, by someone other than Legato's own Apps;
	// payload PRChangesRequestedPayload.
	EventPRChangesRequested
	// EventOperatorItemsChanged: an agent posted, updated or cleared an
	// operator item (for_operator). Payload: OperatorItemsChangedPayload.
	EventOperatorItemsChanged
	// EventAgentStageChanged: an agent place's stage changed (see
	// docs/ai/agent-states.md § Stages). Payload: AgentStageChangedPayload.
	EventAgentStageChanged
	// EventWorkMilestone: something happened to a task's work that moves
	// an agent place's stage once (a pull request opened, ready or merged,
	// a review pass started, feedback delivered, a pass submitted).
	// Payload: WorkMilestonePayload.
	EventWorkMilestone
	// EventSubscriptionUsageChanged: this process kept a new subscription
	// usage reading (docs/ai/usage.md). No payload.
	EventSubscriptionUsageChanged
	// EventSubscriptionUsageInvalidated: another process kept one (IPC
	// usage_changed). No payload; never sent on over IPC again.
	EventSubscriptionUsageInvalidated
	// EventSubscriptionUsageRefreshRequested: a process that does not poll
	// asked the one that does to read now (IPC usage_refresh). No payload.
	EventSubscriptionUsageRefreshRequested
	// EventToolsChanged: another process (legato tools) updated or rolled
	// back a tool Legato keeps current (IPC tools_changed). No payload.
	EventToolsChanged
	// EventManagedHookRunsRecorded: runs of an execution's managed hooks
	// were recorded (the broker op agent.managed_hooks, or the host's own).
	// Payload: ManagedHookRunsRecordedPayload.
	EventManagedHookRunsRecorded
	// EventCredentialChannelsChanged: the channel host found an
	// execution's SSH agent socket it cannot serve, or served one it could
	// not before (LEG-720). No payload.
	EventCredentialChannelsChanged
	// EventWorkItemsChanged: the state engine wrote work items, or swept
	// them and found nothing to write (no TaskIDs). Payload:
	// WorkItemsChangedPayload.
	EventWorkItemsChanged
	// EventWorkConditionsChanged: what was declared that cards wait for
	// changed. Payload: CardsPayload.
	EventWorkConditionsChanged
	// EventDesignChanged: a design was submitted, commented on, decided,
	// completed or withdrawn (LEG-768). Payload: DesignChangedPayload.
	EventDesignChanged
	// EventKnowledgeChanged: a task wrote a page of the knowledge base
	// (LEG-836), published by the process that wrote it, after the write.
	// Payload: KnowledgeChangedPayload.
	EventKnowledgeChanged
	// EventEvalScoresChanged: eval scores were written or superseded
	// (LEG-934), published by the process that wrote them and passed to the
	// others by IPC eval_scores_changed. Payload: EvalScoresChangedPayload.
	EventEvalScoresChanged
	// EventPluginRecordsChanged: a plugin's store tool kept a record for an
	// agent's task (LEG-1042), passed on by IPC plugin_records_changed from
	// the process that kept it. Payload: PluginRecordsChangedPayload.
	EventPluginRecordsChanged
	// EventKnowledgeRoomChanged: a knowledge room was changed, saved or
	// closed (LEG-1048), published by the process that changed it and
	// passed to the others by IPC knowledge_room_changed. Payload:
	// KnowledgeRoomChangedPayload.
	EventKnowledgeRoomChanged
)

// CardsPayload names the cards an event is about (EventCardsRefreshed, and
// EventCardUpdated where Legato itself changed what is shown of them).
type CardsPayload struct {
	TaskIDs []string
}

// WorkItemsChangedPayload names the work items the state engine wrote or
// dropped, and the revision of that write. AsOf is when their facts were
// read; Sweep says every item's were, but those of Unread. Resync says any
// item may have changed: there were too many to name. Instance is the Legato
// (its instance ID) whose items they are, set where they leave the process.
type WorkItemsChangedPayload struct {
	Instance string    `json:"instance,omitempty"`
	TaskIDs  []string  `json:"task_ids,omitempty"`
	Revision int64     `json:"revision"`
	AsOf     time.Time `json:"as_of"`
	Sweep    bool      `json:"sweep,omitempty"`
	Resync   bool      `json:"resync,omitempty"`
	Unread   []string  `json:"unread,omitempty"`
}

// PRRef is a pull request; Repo is owner/name, lower case.
type PRRef struct {
	Repo   string
	Number int
}

// PRStatusUpdatedPayload names the pull requests read, or pushed to, and the
// tasks whose links to pull requests changed (with the pull requests they
// have now).
type PRStatusUpdatedPayload struct {
	PRs     []PRRef
	TaskIDs []string
}

// ManagedHookRunsRecordedPayload names the task and execution whose managed
// hook runs were recorded.
type ManagedHookRunsRecordedPayload struct {
	TaskID      string
	ExecutionID string
}

// WorkMilestonePayload is a stage milestone for one agent place: a task's
// slot ("" for main), or a workflow agent's execution (ExecutionID). Back
// says it may move the stage back (review feedback, new work); every other
// milestone only moves it forward.
type WorkMilestonePayload struct {
	TaskID      string
	Slot        string
	ExecutionID string
	Stage       string
	Reason      string
	Back        bool
}

// AgentStageChangedPayload is an agent place's new stage. TaskID is the
// card's task; Slot "main" or a named slot; ExecutionID is set for a
// workflow agent, whose place is its execution.
type AgentStageChangedPayload struct {
	TaskID      string
	Slot        string
	ExecutionID string
	Stage       string
	Reason      string
	Source      string
}

// OperatorItemsChangedPayload names the task whose agent's operator items
// changed.
type OperatorItemsChangedPayload struct {
	TaskID string
	ItemID string
}

// ScopeChangedPayload names the origin whose Scope pins changed.
type ScopeChangedPayload struct {
	Origin string
}

// PRChangesRequestedPayload is a new changes-requested review on a task's
// pull request.
type PRChangesRequestedPayload struct {
	TaskID   string
	Repo     string
	Number   int
	URL      string
	ReviewID int64
	Reviewer string
}

// ReeveSpokePayload is what became of one line the Reeve said.
type ReeveSpokePayload struct {
	TaskID string
	Text   string
	// State is made, sent, playing, played, failed or dropped.
	State string
	// Line numbers the line, the same in every event about it.
	Line int64
}

// ErrorPayload carries structured error information for error events.
type ErrorPayload struct {
	ErrorType string // "offline", "auth_failed", "transition_failed", "rate_limited"
	Message   string
	TicketKey string // affected ticket, empty for general errors
}

// AgentDiedPayload is published when an agent's tmux session is detected as dead.
type AgentDiedPayload struct {
	TaskID       string
	ParentTaskID string // empty for non-swarm agents
	SubtaskID    string // empty for non-swarm agents
	Role         string
	// Slot is the agent slot that ended: empty for the task's main slot,
	// which is the task's agent; a named slot (a reviewer) otherwise.
	Slot string
}

type AgentActivityChangedPayload struct {
	TaskID   string
	Activity string
}

// AgentChimeraDiscoveredPayload is published when a Chimera lockfile is
// discovered for an agent session, meaning the web UI can now render the
// structured NativeAgentPanel instead of the xterm terminal.
type AgentChimeraDiscoveredPayload struct {
	TaskID string
}

// SwarmChangedPayload is published when a swarm sub-task changes state.
type SwarmChangedPayload struct {
	ParentTaskID string
	SubtaskID    string
	NewStatus    string
}

// PlanProposedPayload is published when a conductor submits a plan for approval.
// Carries enough context for the TUI to open the plan-approval overlay and
// reply to the conductor's CLI when the user verdicts.
type PlanProposedPayload struct {
	ParentTaskID string
	PlanPath     string
	ReplySocket  string
	Mode         string // "extension" for append-to-existing-swarm plans, empty for normal proposals
}

// ReviewChangedPayload is published when a review tour mutates: steps synced,
// annotation added, transcript entry appended, or status changed.
type ReviewChangedPayload struct {
	TourID string
	TaskID string
	StepID string // empty when the change is tour-wide
	Kind   string // "synced", "annotated", "question", "answer", "ready", "reviewed"
}

// PlanChangedPayload identifies a durable plan mutation for live UI refreshes.
type PlanChangedPayload struct {
	PlanID     string
	TaskID     string
	RevisionID string
	Kind       string
}

// DesignChangedPayload names a design that changed and how.
type DesignChangedPayload struct {
	DesignID   string
	TaskID     string
	RevisionID string
	Kind       string
}

// EvalScoresChangedPayload names the runs whose eval scores were written
// or superseded, and the evals that scored them; Resync, with no runs, says
// any run's may have changed.
type EvalScoresChangedPayload struct {
	RunIDs []string
	Evals  []string
	Resync bool
}

// KnowledgeChangedPayload names the task that wrote a knowledge page.
type KnowledgeChangedPayload struct {
	TaskID string
}

// KnowledgeRoomChangedPayload names the knowledge room that changed.
type KnowledgeRoomChangedPayload struct {
	RoomID string
}

type LearningChangedPayload struct {
	LearningID string
	Kind       string
}

type AttentionChangedPayload struct {
	ItemID    string
	Producer  string
	SourceKey string
	Kind      string
}

// AgentUIChangedPayload is published when an agent shows, replaces or loses
// an item in Legato's UI: an artifact in the side panel or a card in the
// conversation.
type AgentUIChangedPayload struct {
	TaskID    string
	ItemID    string
	Placement string
	Revision  int
	Kind      string // "shown", "deleted"
}

// PluginRecordsChangedPayload names the agent whose call kept a record, and
// the plugin.
type PluginRecordsChangedPayload struct {
	AgentID string
	Plugin  string
}

// ApprovalChangedPayload is published when an approval request is created or
// closed: decided, dismissed, withdrawn, expired or failed.
type ApprovalChangedPayload struct {
	ApprovalID string
	TaskID     string
	Source     string
	Kind       string // "created", or the approval's new status
}

type WorkflowChangedPayload struct {
	RunID  string
	StepID string
	Kind   string
}

type Event struct {
	Type    EventType
	Payload interface{}
	At      time.Time
}

type Bus struct {
	mu            sync.RWMutex
	subs          map[EventType][]chan Event
	invalidations map[chan struct{}]map[EventType]bool
}

func New() *Bus {
	return &Bus{
		subs:          make(map[EventType][]chan Event),
		invalidations: make(map[chan struct{}]map[EventType]bool),
	}
}

// SubscribeInvalidations coalesces changes into a pending snapshot request.
// Consume before reading authoritative state: a mutation during the read then
// leaves another request pending, even if ordinary event buffers are saturated.
func (b *Bus) SubscribeInvalidations(types ...EventType) (<-chan struct{}, func()) {
	b.mu.Lock()
	ch := make(chan struct{}, 1)
	selected := make(map[EventType]bool, len(types))
	for _, typ := range types {
		selected[typ] = true
	}
	b.invalidations[ch] = selected
	b.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			delete(b.invalidations, ch)
			close(ch)
		})
	}
}

func (b *Bus) Subscribe(eventType EventType) <-chan Event {
	b.mu.Lock()
	defer b.mu.Unlock()
	ch := make(chan Event, 64)
	b.subs[eventType] = append(b.subs[eventType], ch)
	return ch
}

func (b *Bus) Publish(event Event) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	for ch, types := range b.invalidations {
		if types[event.Type] {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}
	for _, ch := range b.subs[event.Type] {
		select {
		case ch <- event:
		default:
		}
	}
}

func (b *Bus) Unsubscribe(ch <-chan Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for eventType, subs := range b.subs {
		for i, sub := range subs {
			if sub == ch {
				close(sub)
				b.subs[eventType] = append(subs[:i], subs[i+1:]...)
				return
			}
		}
	}
}
