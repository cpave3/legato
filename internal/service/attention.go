package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

type AttentionNavigation struct {
	Kind   string `json:"kind"`
	Target string `json:"target"`
}

// AttentionActionUpdate is the action that installs an update (Legato's, a
// tool's or CodeEval's): as risky as the install routes it stands for.
const AttentionActionUpdate = "update"

type AttentionAction struct {
	ID              string `json:"id"`
	Label           string `json:"label"`
	Kind            string `json:"kind"`
	Intent          string `json:"intent,omitempty"`
	RequiresText    bool   `json:"requires_text,omitempty"`
	RequiresConfirm bool   `json:"requires_confirmation,omitempty"`
	// Confirmation is what a client asks the person before an action that
	// requires confirmation; empty when the click is confirmation enough.
	Confirmation string `json:"confirmation,omitempty"`
	// Href is where a navigate action goes when not to the item's own
	// navigation: an http(s) address outside Legato (a task on a worker),
	// or a path of the web UI.
	Href string `json:"href,omitempty"`
	// Text is what a copy action puts on the clipboard. A client copies it
	// and calls nothing.
	Text string `json:"text,omitempty"`
	// Picks is what an execute action asks the operator to choose before
	// it runs, sent as the request's text: "macro" for a macro's name. A
	// client that cannot offer the choice leaves the action out.
	Picks string `json:"picks,omitempty"`
}

// AttentionPicksMacro is an action that runs with a macro the operator
// picks.
const AttentionPicksMacro = "macro"

const (
	AttentionSignalPlanDecision = "plan_decision"
	AttentionSignalReviewReady  = "review_ready"
	// AttentionSignalPRMergeBlocked is a pull request something blocks that
	// an agent or a review loop is on; AttentionSignalPRNeedsYou one only
	// the operator can move on (LEG-733).
	AttentionSignalPRMergeBlocked     = "pr_merge_blocked"
	AttentionSignalPRNeedsYou         = "pr_needs_you"
	AttentionSignalAgentWaiting       = "agent_waiting"
	AttentionSignalAgentError         = "agent_error"
	AttentionSignalWorkflowManualGate = "workflow_manual_gate"
	// AttentionSignalWorkflowAgentAsks is a step's agent waiting for the
	// operator's answer; AttentionSignalWorkflowWaitingAgent one idle, in
	// error or ended before its step was done.
	AttentionSignalWorkflowAgentAsks    = "workflow_agent_asks"
	AttentionSignalWorkflowWaitingAgent = "workflow_waiting_agent"
	// AttentionSignalWorkflowPaused is a run held at a step that failed,
	// until the operator chooses; AttentionSignalWorkflowFailed a run that
	// failed.
	AttentionSignalWorkflowPaused              = "workflow_paused"
	AttentionSignalWorkflowFailed              = "workflow_failed"
	AttentionSignalWorkflowTriggerInput        = "workflow_trigger_input"
	AttentionSignalWorkflowTriggerConfirmation = "workflow_trigger_confirmation"
	AttentionSignalWorkflowTriggerFailed       = "workflow_trigger_failed"
	AttentionSignalWorkflowTriggerLoopStop     = "workflow_trigger_loop_stop"
	AttentionSignalWorkflowCompletion          = "workflow_completion"
	AttentionSignalWorkflowReviewStuck         = "workflow_review_stuck"
	// AttentionSignalWorkflowReviewAuthor is a run's review loop waiting
	// on an author who will not move it alone: a person, or an agent
	// author that waits on the operator, stopped or ended (LEG-543).
	AttentionSignalWorkflowReviewAuthor = "workflow_review_author"
	// AttentionSignalWorkflowReviewSteward is a run's stewarded review
	// loop that needs the operator without being stuck: held (Stop
	// watching), or a person dismissed legato-reviews' approval with no
	// push (LEG-593).
	AttentionSignalWorkflowReviewSteward = "workflow_review_steward"
	// AttentionSignalWorkflowReviewIdle is the notice that a run's steward
	// ended idle: nothing waits on the operator.
	AttentionSignalWorkflowReviewIdle = "workflow_review_idle"
	// AttentionSignalWorkflowReviewBrief is a run's review loop held by
	// its human gate until the operator works through its review brief
	// (review brief 2/3).
	AttentionSignalWorkflowReviewBrief = "workflow_review_brief"
	// AttentionSignalWorkflowMergeWaiting is a run's github.pr.wait step
	// waiting for the operator to review and merge its pull request
	// (LEG-614).
	AttentionSignalWorkflowMergeWaiting = "workflow_merge_waiting"
	// AttentionSignalWorkflowGate is a run's gate step asking the
	// operator to choose one of its options (LEG-486).
	AttentionSignalWorkflowGate        = "workflow_gate"
	AttentionSignalLearningCuratorWork = "learning_curator_work"
	AttentionSignalApproval            = "approval"
	AttentionSignalDevicesReset        = "devices_reset"
	AttentionSignalAgentsInterrupted   = "agents_interrupted"
)

var defaultAttentionSignals = []string{
	AttentionSignalWorkQuestion,
	AttentionSignalWorkApproval,
	AttentionSignalWorkPlan,
	AttentionSignalWorkDesign,
	AttentionSignalWorkBrief,
	AttentionSignalWorkGate,
	AttentionSignalWorkManual,
	AttentionSignalWorkStuck,
	AttentionSignalWorkMerge,
	AttentionSignalWorkReview,
	AttentionSignalWorkBringHome,
	AttentionSignalWorkStall,
	AttentionSignalWorkCycle,
	AttentionSignalWorkAway,
	AttentionSignalWorkUntied,
	AttentionSignalNativeSecurityIncident,
	AttentionSignalUsageProfileSwitched,
	AttentionSignalPlanDecision,
	AttentionSignalReviewReady,
	AttentionSignalPRMergeBlocked,
	AttentionSignalPRNeedsYou,
	AttentionSignalAgentWaiting,
	AttentionSignalAgentError,
	AttentionSignalWorkflowManualGate,
	AttentionSignalWorkflowAgentAsks,
	AttentionSignalWorkflowWaitingAgent,
	AttentionSignalWorkflowPaused,
	AttentionSignalWorkflowFailed,
	AttentionSignalWorkflowReviewStuck,
	AttentionSignalWorkflowReviewAuthor,
	AttentionSignalWorkflowReviewSteward,
	AttentionSignalWorkflowReviewIdle,
	AttentionSignalWorkflowReviewBrief,
	AttentionSignalWorkflowMergeWaiting,
	AttentionSignalWorkflowGate,
	AttentionSignalWorkflowTriggerInput,
	AttentionSignalWorkflowTriggerConfirmation,
	AttentionSignalWorkflowTriggerFailed,
	AttentionSignalWorkflowTriggerLoopStop,
	AttentionSignalApproval,
	AttentionSignalDevicesReset,
	AttentionSignalAgentsInterrupted,
	AttentionSignalPRsUnreviewed,
	AttentionSignalDelegationFailed,
	AttentionSignalCaseReplyFailed,
	AttentionSignalIntegrationDisconnected,
	AttentionSignalIntegrationReadOnly,
	AttentionSignalArgusCase,
	AttentionSignalArgusNeedsYou,
	AttentionSignalUpdateAvailable,
	AttentionSignalRestartRolledBack,
	AttentionSignalEngramBootFailed,
	AttentionSignalManagedHookWarning,
	AttentionSignalSSHAgentUnserved,
	AttentionSignalKnowledgeSync,
	AttentionSignalSettingsRestart,
	AttentionSignalSettingsFileInvalid,
	AttentionSignalSettingsMove,
	AttentionSignalReevePeer,
	AttentionSignalWorkerNotAccepting,
	AttentionSignalWorkerUnreachable,
	AttentionSignalOperatorAction,
	AttentionSignalOperatorQuestion,
	AttentionSignalOperatorDone,
	AttentionSignalOperatorOther,
}

var knownAttentionSignals = map[string]bool{
	AttentionSignalWorkQuestion:                true,
	AttentionSignalWorkApproval:                true,
	AttentionSignalWorkPlan:                    true,
	AttentionSignalWorkDesign:                  true,
	AttentionSignalWorkBrief:                   true,
	AttentionSignalWorkGate:                    true,
	AttentionSignalWorkManual:                  true,
	AttentionSignalWorkStuck:                   true,
	AttentionSignalWorkMerge:                   true,
	AttentionSignalWorkReview:                  true,
	AttentionSignalWorkBringHome:               true,
	AttentionSignalWorkStall:                   true,
	AttentionSignalWorkCycle:                   true,
	AttentionSignalWorkAway:                    true,
	AttentionSignalWorkUntied:                  true,
	AttentionSignalNativeSecurityIncident:      true,
	AttentionSignalUsageProfileSwitched:        true,
	AttentionSignalPlanDecision:                true,
	AttentionSignalReviewReady:                 true,
	AttentionSignalPRMergeBlocked:              true,
	AttentionSignalPRNeedsYou:                  true,
	AttentionSignalAgentWaiting:                true,
	AttentionSignalAgentError:                  true,
	AttentionSignalWorkflowManualGate:          true,
	AttentionSignalWorkflowAgentAsks:           true,
	AttentionSignalWorkflowWaitingAgent:        true,
	AttentionSignalWorkflowPaused:              true,
	AttentionSignalWorkflowFailed:              true,
	AttentionSignalWorkflowReviewStuck:         true,
	AttentionSignalWorkflowReviewAuthor:        true,
	AttentionSignalWorkflowReviewSteward:       true,
	AttentionSignalWorkflowReviewIdle:          true,
	AttentionSignalWorkflowReviewBrief:         true,
	AttentionSignalWorkflowMergeWaiting:        true,
	AttentionSignalWorkflowGate:                true,
	AttentionSignalWorkflowTriggerInput:        true,
	AttentionSignalWorkflowTriggerConfirmation: true,
	AttentionSignalWorkflowTriggerFailed:       true,
	AttentionSignalWorkflowTriggerLoopStop:     true,
	AttentionSignalWorkflowCompletion:          true,
	AttentionSignalLearningCuratorWork:         true,
	AttentionSignalApproval:                    true,
	AttentionSignalDevicesReset:                true,
	AttentionSignalAgentsInterrupted:           true,
	AttentionSignalPRsUnreviewed:               true,
	AttentionSignalDelegationFailed:            true,
	AttentionSignalCaseReplyFailed:             true,
	AttentionSignalIntegrationDisconnected:     true,
	AttentionSignalIntegrationReadOnly:         true,
	AttentionSignalArgusCase:                   true,
	AttentionSignalArgusNeedsYou:               true,
	AttentionSignalUpdateAvailable:             true,
	AttentionSignalRestartRolledBack:           true,
	AttentionSignalEngramBootFailed:            true,
	AttentionSignalManagedHookWarning:          true,
	AttentionSignalSSHAgentUnserved:            true,
	AttentionSignalKnowledgeSync:               true,
	AttentionSignalSettingsRestart:             true,
	AttentionSignalSettingsFileInvalid:         true,
	AttentionSignalSettingsMove:                true,
	AttentionSignalReevePeer:                   true,
	AttentionSignalHandoffDone:                 true,
	AttentionSignalHandoffFailed:               true,
	AttentionSignalHandoffReviewStuck:          true,
	AttentionSignalHandoffLost:                 true,
	AttentionSignalWorkerNotAccepting:          true,
	AttentionSignalWorkerUnreachable:           true,
	AttentionSignalOperatorAction:              true,
	AttentionSignalOperatorQuestion:            true,
	AttentionSignalOperatorDone:                true,
	AttentionSignalOperatorOther:               true,
}

type AttentionInput struct {
	Producer       string
	SignalKind     string
	SourceKey      string
	SourceRevision string
	TaskID         string
	WorkspaceID    *int
	Title          string
	Reason         string
	Detail         string
	Category       string
	Urgency        string
	Navigation     AttentionNavigation
	Actions        []AttentionAction
}

type AttentionItem struct {
	ID                string              `json:"id"`
	Producer          string              `json:"producer"`
	SignalKind        string              `json:"signal_kind"`
	SourceKey         string              `json:"source_key"`
	SourceRevision    string              `json:"source_revision"`
	TaskID            string              `json:"task_id,omitempty"`
	WorkspaceID       *int                `json:"workspace_id,omitempty"`
	Title             string              `json:"title"`
	Reason            string              `json:"reason"`
	Detail            string              `json:"detail,omitempty"`
	Category          string              `json:"category"`
	Urgency           string              `json:"urgency"`
	Navigation        AttentionNavigation `json:"navigation"`
	Actions           []AttentionAction   `json:"actions"`
	Status            string              `json:"status"`
	DismissedRevision string              `json:"dismissed_revision,omitempty"`
	CreatedAt         string              `json:"created_at"`
	UpdatedAt         string              `json:"updated_at"`
	// RailGroup is the rail group the item is switched with; only the
	// rail view (RailView) sets it.
	RailGroup string `json:"rail_group,omitempty"`
	// Tier is who the item is for: needs_you, alert or fyi (AttentionTierOf).
	Tier string `json:"tier"`
	// Rank is the item's place in the one order of them all, from 1.
	Rank int `json:"rank,omitempty"`
	// NoDismiss says the item is a decision, which Dismiss refuses.
	NoDismiss bool `json:"no_dismiss,omitempty"`
	// Decision is the decision the item is, as its work item has it now;
	// Work that item's state, TaskKey its key and WorkHref its page.
	Decision *WorkDecision `json:"decision,omitempty"`
	Work     *CardWork     `json:"work,omitempty"`
	TaskKey  string        `json:"task_key,omitempty"`
	WorkHref string        `json:"work_href,omitempty"`
}

type AttentionFilter struct {
	Producer    string
	Category    string
	Urgency     string
	TaskID      string
	WorkspaceID *int
}

type AttentionActionRequest struct {
	SourceKey        string `json:"-"`
	ActionID         string `json:"action_id,omitempty"`
	ExpectedRevision string `json:"expected_revision"`
	Text             string `json:"text,omitempty"`
	Confirmed        bool   `json:"confirmed,omitempty"`
}

// AttentionElsewhereError refuses an action because what it would start
// is going already, elsewhere: Href is where (a path of the web UI), which a
// client opens instead. The review prompt's Start review passes refuses so
// on a pull request a review loop holds (LEG-597).
type AttentionElsewhereError struct {
	Err  error
	Href string
}

func (e *AttentionElsewhereError) Error() string { return e.Err.Error() }
func (e *AttentionElsewhereError) Unwrap() error { return e.Err }

type AttentionActionHandler interface {
	Execute(context.Context, AttentionActionRequest) error
}

type AttentionProducer interface {
	Producer() string
	Snapshot(context.Context) ([]AttentionInput, error)
}

var ErrAttentionConflict = errors.New("attention item changed; refresh and try again")

var attentionReconcileLocks sync.Map

type AttentionService struct {
	store            *store.Store
	bus              *events.Bus
	handlerMu        sync.RWMutex
	handlers         map[string]AttentionActionHandler
	producerMu       sync.RWMutex
	producers        map[string]AttentionProducer
	eventToProducers map[events.EventType][]string
	// failures is each producer's last logged reconcile failure.
	failuresMu sync.Mutex
	failures   map[string]string
	// work is the state engine as the items are joined to it, nil for none.
	work AttentionWork
}

func NewAttentionService(s *store.Store, bus *events.Bus) *AttentionService {
	return &AttentionService{
		store: s, bus: bus,
		handlers:         map[string]AttentionActionHandler{},
		producers:        map[string]AttentionProducer{},
		eventToProducers: map[events.EventType][]string{},
		failures:         map[string]string{},
	}
}

// StartEventReconciliation reconciles each producer on its source events.
// Call once after all producers are registered. Events that come while a
// producer reconciles are one more reconcile after it, so the last of a
// burst is never lost and a long burst never queues up.
func (s *AttentionService) StartEventReconciliation(ctx context.Context) func() {
	if s.bus == nil {
		return func() {}
	}
	byProducer := map[string][]events.EventType{}
	for eventType, producers := range s.eventToProducers {
		for _, producer := range producers {
			byProducer[producer] = append(byProducer[producer], eventType)
		}
	}
	var stops []func()
	for producer, eventTypes := range byProducer {
		changes, stop := s.bus.SubscribeInvalidations(eventTypes...)
		stops = append(stops, stop)
		go func() {
			for range changes {
				s.reconcileLogged(ctx, producer)
			}
		}()
	}
	return func() {
		for _, stop := range stops {
			stop()
		}
	}
}

// AttentionSweepInterval is how often every producer is asked again what
// is still true, for changes no event told of.
const AttentionSweepInterval = time.Minute

// StartSweep reconciles every producer each interval until ctx is done.
func (s *AttentionService) StartSweep(ctx context.Context, interval time.Duration) {
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.sweep(ctx)
			}
		}
	}()
}

func (s *AttentionService) sweep(ctx context.Context) {
	if err := s.Retire(ctx); err != nil && ctx.Err() == nil {
		log.Printf("attention: %v", err)
	}
	for _, name := range s.producerNames() {
		s.reconcileLogged(ctx, name)
	}
}

// reconcileLogged reconciles a producer and logs why it failed, once until
// the failure changes.
func (s *AttentionService) reconcileLogged(ctx context.Context, producer string) {
	err := s.Reconcile(ctx, producer)
	failure := ""
	if err != nil {
		failure = err.Error()
	}
	s.failuresMu.Lock()
	changed := s.failures[producer] != failure
	s.failures[producer] = failure
	s.failuresMu.Unlock()
	if changed && failure != "" && ctx.Err() == nil {
		log.Printf("attention: %s", failure)
	}
}

func (s *AttentionService) producerNames() []string {
	s.producerMu.RLock()
	defer s.producerMu.RUnlock()
	names := make([]string, 0, len(s.producers))
	for name := range s.producers {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func (s *AttentionService) RegisterProducer(producer AttentionProducer) error {
	if producer == nil || strings.TrimSpace(producer.Producer()) == "" {
		return fmt.Errorf("attention producer requires a name")
	}
	s.producerMu.Lock()
	defer s.producerMu.Unlock()
	name := producer.Producer()
	if _, exists := s.producers[name]; exists {
		return fmt.Errorf("attention producer %q already registered", name)
	}
	s.producers[name] = producer
	return nil
}

// RegisterProducerWithEvents registers a producer and maps source events
// to trigger reconciliation for that producer.
func (s *AttentionService) RegisterProducerWithEvents(producer AttentionProducer, eventTypes ...events.EventType) error {
	if err := s.RegisterProducer(producer); err != nil {
		return err
	}
	for _, eventType := range eventTypes {
		s.eventToProducers[eventType] = append(s.eventToProducers[eventType], producer.Producer())
	}
	return nil
}

// HasProducer says whether a producer of that name is registered.
func (s *AttentionService) HasProducer(name string) bool {
	s.producerMu.RLock()
	defer s.producerMu.RUnlock()
	_, ok := s.producers[name]
	return ok
}

func (s *AttentionService) RegisterHandler(producer string, handler AttentionActionHandler) error {
	if strings.TrimSpace(producer) == "" || handler == nil {
		return fmt.Errorf("attention handler requires producer and handler")
	}
	s.handlerMu.Lock()
	defer s.handlerMu.Unlock()
	if _, exists := s.handlers[producer]; exists {
		return fmt.Errorf("attention handler already registered for %q", producer)
	}
	s.handlers[producer] = handler
	return nil
}

func (s *AttentionService) Reconcile(ctx context.Context, producerName string) error {
	lockValue, _ := attentionReconcileLocks.LoadOrStore(producerName, &sync.Mutex{})
	lock := lockValue.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	s.producerMu.RLock()
	producer := s.producers[producerName]
	s.producerMu.RUnlock()
	if producer == nil {
		return fmt.Errorf("attention producer %q is not registered", producerName)
	}
	inputs, err := producer.Snapshot(ctx)
	if err != nil {
		return fmt.Errorf("reconciling attention producer %q: %w", producerName, err)
	}
	// An eval task's items are never listed (IsEval): left out here, one
	// listed before its task was marked is resolved as stale.
	marks, err := ReadEvalMarks(ctx, s.store)
	if err != nil {
		return fmt.Errorf("reconciling attention producer %q: %w", producerName, err)
	}
	// One refused item is reported and keeps what was last known of it; it
	// never stops the others from being added, or the stale from clearing.
	var refused []error
	keys := make([]string, 0, len(inputs))
	for _, input := range inputs {
		if input.Producer != "" && input.Producer != producerName {
			return fmt.Errorf("attention producer %q returned item for %q", producerName, input.Producer)
		}
		if marks.IsEval(input.TaskID) {
			continue
		}
		input.Producer = producerName
		if _, err := s.upsert(ctx, input); err != nil {
			refused = append(refused, fmt.Errorf("reconciling attention producer %q: item %q: %w", producerName, input.SourceKey, err))
		}
		keys = append(keys, input.SourceKey)
	}
	resolved, err := s.store.ResolveAttentionItemsMissing(ctx, producerName, keys)
	if err != nil {
		refused = append(refused, fmt.Errorf("resolving stale attention for %q: %w", producerName, err))
	}
	if resolved > 0 {
		s.publish(&store.AttentionItem{Producer: producerName}, "resolved")
	}
	if producerName == WorkAttentionProducer {
		refused = append(refused, s.reopenDecisions(ctx))
	}
	return errors.Join(refused...)
}

func (s *AttentionService) ReconcileAll(ctx context.Context) error {
	var errs []error
	for _, name := range s.producerNames() {
		if err := s.Reconcile(ctx, name); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// ErrAttentionEval refuses an item of an eval task, which Attention never
// lists (IsEval).
var ErrAttentionEval = errors.New("an eval task's item is never listed in Attention")

func (s *AttentionService) Upsert(ctx context.Context, input AttentionInput) (*AttentionItem, error) {
	if eval, err := IsEval(ctx, s.store, input.TaskID); err != nil {
		return nil, err
	} else if eval {
		return nil, ErrAttentionEval
	}
	return s.upsert(ctx, input)
}

// upsert is Upsert of an item whose task is known to be no eval task.
func (s *AttentionService) upsert(ctx context.Context, input AttentionInput) (*AttentionItem, error) {
	if err := validateAttentionInput(input); err != nil {
		return nil, err
	}
	navigation, _ := json.Marshal(input.Navigation)
	actions, _ := json.Marshal(input.Actions)
	stored, changed, err := s.store.UpsertAttentionItem(ctx, store.AttentionItem{
		ID: randomPlanID("att-"), Producer: input.Producer, SourceKey: input.SourceKey,
		SourceRevision: input.SourceRevision, TaskID: input.TaskID, WorkspaceID: input.WorkspaceID,
		Title: input.Title, Reason: input.Reason, Detail: input.Detail, Category: input.Category,
		Urgency: input.Urgency, SignalKind: input.SignalKind, NavigationJSON: string(navigation), ActionsJSON: string(actions),
	})
	if err != nil {
		return nil, err
	}
	if changed {
		s.publish(stored, "upserted")
	}
	return decodeAttentionItem(*stored)
}

func (s *AttentionService) CountsBySignal(ctx context.Context) (map[string]map[string]int, error) {
	return s.store.AttentionItemCountsBySignal(ctx)
}

// Count is how many items List gives.
func (s *AttentionService) Count(ctx context.Context) (int, error) {
	items, err := s.open(ctx)
	return len(items), err
}

// List is the open items in the one order of them (attention_stream.go), each
// with the decision it is.
func (s *AttentionService) List(ctx context.Context, filter AttentionFilter) ([]AttentionItem, error) {
	items, unread, err := s.listed(ctx)
	if unread != nil && ctx.Err() == nil {
		log.Printf("attention: reading the work: %v", unread)
	}
	return slices.DeleteFunc(items, func(item AttentionItem) bool { return !filter.takes(item) }), err
}

// listed is the list, and why the work it is joined to could not be read.
func (s *AttentionService) listed(ctx context.Context) (items []AttentionItem, unread, err error) {
	if items, err = s.open(ctx); err != nil {
		return nil, nil, err
	}
	unread = s.join(ctx, items)
	order(items)
	return items, unread, nil
}

// open is every open item, one for each wait.
func (s *AttentionService) open(ctx context.Context) ([]AttentionItem, error) {
	stored, err := s.store.ListAttentionItems(ctx, "open", defaultAttentionSignals)
	if err != nil {
		return nil, err
	}
	// One whose task was marked since it was listed waits for its
	// producer's next reconcile to resolve it; it is never shown.
	marks, err := ReadEvalMarks(ctx, s.store)
	if err != nil {
		return nil, err
	}
	items := make([]AttentionItem, 0, len(stored))
	for _, candidate := range stored {
		if slices.Contains(RetiredAttentionProducers, candidate.Producer) && !s.HasProducer(candidate.Producer) {
			continue
		}
		if marks.IsEval(candidate.TaskID) {
			continue
		}
		item, err := decodeAttentionItem(candidate)
		if err != nil {
			return nil, err
		}
		items = append(items, *item)
	}
	return s.withoutRepeats(ctx, items)
}

func (f AttentionFilter) takes(item AttentionItem) bool {
	for _, of := range [][2]string{{f.Producer, item.Producer}, {f.Category, item.Category}, {f.Urgency, item.Urgency}, {f.TaskID, item.TaskID}} {
		if of[0] != "" && of[0] != of[1] {
			return false
		}
	}
	return f.WorkspaceID == nil || (item.WorkspaceID != nil && *item.WorkspaceID == *f.WorkspaceID)
}

func (s *AttentionService) Execute(ctx context.Context, id string, request AttentionActionRequest) error {
	stored, err := s.store.GetAttentionItem(ctx, id)
	if err != nil {
		return err
	}
	if stored.Status != "open" || stored.SourceRevision != request.ExpectedRevision {
		return ErrAttentionConflict
	}
	item, err := decodeAttentionItem(*stored)
	if err != nil {
		return err
	}
	var declared *AttentionAction
	for i := range item.Actions {
		if item.Actions[i].ID == request.ActionID {
			declared = &item.Actions[i]
			break
		}
	}
	if declared == nil || declared.Kind != "execute" {
		return fmt.Errorf("attention action %q is not executable", request.ActionID)
	}
	if declared.RequiresText && strings.TrimSpace(request.Text) == "" {
		return fmt.Errorf("attention action %q requires text", request.ActionID)
	}
	if declared.Picks != "" && strings.TrimSpace(request.Text) == "" {
		return fmt.Errorf("attention action %q needs a %s picked", request.ActionID, declared.Picks)
	}
	if declared.RequiresConfirm && !request.Confirmed {
		return fmt.Errorf("attention action %q requires confirmation", request.ActionID)
	}
	s.handlerMu.RLock()
	handler := s.handlers[item.Producer]
	s.handlerMu.RUnlock()
	if handler == nil {
		return fmt.Errorf("attention producer %q has no action handler", item.Producer)
	}
	request.SourceKey = item.SourceKey
	if err := handler.Execute(ctx, request); err != nil {
		return err
	}
	s.producerMu.RLock()
	_, hasProducer := s.producers[item.Producer]
	s.producerMu.RUnlock()
	if hasProducer {
		if err := s.Reconcile(ctx, item.Producer); err != nil {
			return err
		}
	}
	current, err := s.store.GetAttentionItem(ctx, id)
	if err == nil {
		s.publish(current, "acted")
	}
	return err
}

// Dismiss takes an item out of the list until its revision moves. A decision
// is refused (ErrAttentionDecision).
func (s *AttentionService) Dismiss(ctx context.Context, id, sourceRevision string) error {
	if stored, err := s.store.GetAttentionItem(ctx, id); err == nil {
		if err := s.refuseDismissal(ctx, stored); err != nil {
			return err
		}
	}
	if err := s.store.DismissAttentionItem(ctx, id, sourceRevision); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return ErrAttentionConflict
		}
		return err
	}
	item, err := s.store.GetAttentionItem(ctx, id)
	if err == nil {
		s.publish(item, "dismissed")
	}
	return err
}

func (s *AttentionService) Resolve(ctx context.Context, producer, sourceKey string) error {
	if err := s.store.ResolveAttentionItem(ctx, producer, sourceKey); err != nil {
		return err
	}
	item, err := s.store.GetAttentionItemBySource(ctx, producer, sourceKey)
	if err == nil {
		s.publish(item, "resolved")
	}
	return err
}

func validateAttentionInput(input AttentionInput) error {
	for name, value := range map[string]string{
		"producer": input.Producer, "signal kind": input.SignalKind, "source key": input.SourceKey, "source revision": input.SourceRevision,
		"title": input.Title, "reason": input.Reason, "category": input.Category,
		"urgency": input.Urgency, "navigation kind": input.Navigation.Kind, "navigation target": input.Navigation.Target,
	} {
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("attention %s is required", name)
		}
	}
	if !knownAttentionSignals[input.SignalKind] {
		return fmt.Errorf("unknown attention signal kind %q", input.SignalKind)
	}
	seen := map[string]bool{}
	for _, action := range input.Actions {
		if action.ID == "" || action.Label == "" || action.Kind == "" {
			return fmt.Errorf("attention actions require id, label, and kind")
		}
		if seen[action.ID] {
			return fmt.Errorf("duplicate attention action %q", action.ID)
		}
		seen[action.ID] = true
	}
	return nil
}

func decodeAttentionItem(item store.AttentionItem) (*AttentionItem, error) {
	out := &AttentionItem{
		ID: item.ID, Producer: item.Producer, SignalKind: item.SignalKind, SourceKey: item.SourceKey, SourceRevision: item.SourceRevision,
		TaskID: item.TaskID, WorkspaceID: item.WorkspaceID, Title: item.Title, Reason: item.Reason,
		Detail: item.Detail, Category: item.Category, Urgency: item.Urgency, Status: item.Status,
		DismissedRevision: item.DismissedRevision, CreatedAt: item.CreatedAt, UpdatedAt: item.UpdatedAt,
		Tier: AttentionTierOf(item.SignalKind),
	}
	if err := json.Unmarshal([]byte(item.NavigationJSON), &out.Navigation); err != nil {
		return nil, fmt.Errorf("decoding attention navigation: %w", err)
	}
	if err := json.Unmarshal([]byte(item.ActionsJSON), &out.Actions); err != nil {
		return nil, fmt.Errorf("decoding attention actions: %w", err)
	}
	// An item with no actions has an empty list, never null: clients
	// iterate it.
	if out.Actions == nil {
		out.Actions = []AttentionAction{}
	}
	return out, nil
}

func (s *AttentionService) publish(item *store.AttentionItem, kind string) {
	if s.bus == nil {
		return
	}
	s.bus.Publish(events.Event{Type: events.EventAttentionChanged, Payload: events.AttentionChangedPayload{
		ItemID: item.ID, Producer: item.Producer, SourceKey: item.SourceKey, Kind: kind,
	}})
}
