package service

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// WorkflowAttentionEvents are the events the workflows producer reconciles
// on: a run's own changes, and its agents' (a step's agent that ends or
// stops, a review loop's agent author that stops or starts work again).
var WorkflowAttentionEvents = []events.EventType{
	events.EventWorkflowChanged, events.EventAgentActivityChanged, events.EventAgentStarted,
	events.EventAgentDied, events.EventAgentCompleted,
}

type WorkflowAttentionSource interface {
	ListRuns(ctx context.Context, filter store.WorkflowRunFilter) ([]store.WorkflowRun, error)
	Show(ctx context.Context, runID string) (*store.WorkflowRunView, error)
	TriggerStep(ctx context.Context, runID, stepID string, force bool) (*store.WorkflowRunView, error)
	Retry(ctx context.Context, runID, stepID string, force bool) (*store.WorkflowRunView, error)
	PromptStep(ctx context.Context, runID, stepID string) (*store.WorkflowRunView, error)
	StepAction(ctx context.Context, runID, stepID, action, text string) (*store.WorkflowRunView, error)
	ResumeAgent(ctx context.Context, runID, macro string) (MacroStartResult, error)
}

type WorkflowAttentionAdapter struct {
	workflows WorkflowAttentionSource
}

func NewWorkflowAttentionAdapter(workflows WorkflowAttentionSource) *WorkflowAttentionAdapter {
	return &WorkflowAttentionAdapter{workflows: workflows}
}

func (a *WorkflowAttentionAdapter) Producer() string { return "workflows" }

type workflowAttentionState struct {
	runID    string
	stepID   string
	kind     string // manual | failed | waiting_agent | waiting | author | merge
	revision string
	runTitle string
	// title, when set, is the item's in place of the run's.
	title string
	// card names the run's related card, "" for none.
	card   string
	taskID string
	reason string
	action AttentionAction
	// more are the actions after the first, for a step waiting on its
	// service.
	more []AttentionAction
	// signal, when set, is the item's signal kind (a step waiting on its
	// service names it).
	signal string
}

func (a *WorkflowAttentionAdapter) Snapshot(ctx context.Context) ([]AttentionInput, error) {
	runs, err := a.workflows.ListRuns(ctx, store.WorkflowRunFilter{})
	if err != nil {
		return nil, err
	}
	// An eval run (a shadow, a trial, a judge's) is never listed: it fails
	// and waits where only its eval shows it (IsEval). A source that reads
	// no marks leaves the check to the registry, by the run's own task.
	var marks EvalMarks
	if evals, ok := a.workflows.(EvalReader); ok {
		if marks, err = evals.EvalMarks(ctx); err != nil {
			return nil, err
		}
	}
	var states []workflowAttentionState
	for _, run := range runs {
		if marks.IsEvalRun(run.ID) {
			continue
		}
		if run.NeedsAttention || run.Status == "failed" {
			view, err := a.workflows.Show(ctx, run.ID)
			if err != nil {
				return nil, fmt.Errorf("loading workflow run %s for attention: %w", run.ID, err)
			}
			runStates := a.collectRunStates(run, view)
			for i := range runStates {
				// The item's task is the run's own: name the card it is for.
				runStates[i].card = runCardDetail(run)
			}
			states = append(states, runStates...)
		}
	}
	items := make([]AttentionInput, 0, len(states))
	for _, s := range states {
		signalKind := AttentionSignalWorkflowWaitingAgent
		urgency := "normal"
		switch s.kind {
		case "manual":
			signalKind = AttentionSignalWorkflowManualGate
		case "failed":
			signalKind = AttentionSignalWorkflowFailed
			urgency = "high"
		case "waiting":
			signalKind = AttentionSignalWorkflowReviewStuck
		case "author":
			signalKind = AttentionSignalWorkflowReviewAuthor
		case "merge":
			signalKind = AttentionSignalWorkflowMergeWaiting
		case "gate":
			signalKind = AttentionSignalWorkflowGate
		case "paused":
			signalKind = AttentionSignalWorkflowPaused
			urgency = "high"
		}
		if s.signal != "" {
			signalKind = s.signal
		}
		title := s.runTitle
		if s.title != "" {
			title = s.title
		}
		items = append(items, AttentionInput{
			SignalKind: signalKind,
			SourceKey:  fmt.Sprintf("%s:%s", s.runID, s.stepID), SourceRevision: s.revision,
			TaskID: s.taskID, Title: title, Reason: s.reason, Detail: s.card,
			Category: "workflow", Urgency: urgency,
			Navigation: AttentionNavigation{Kind: "workflow_run", Target: s.runID},
			Actions:    s.actions(),
		})
	}
	notices := slices.DeleteFunc(a.notices(ctx), func(item AttentionInput) bool { return marks.IsEvalRun(item.Navigation.Target) })
	return append(items, notices...), nil
}

// runCardDetail names the card a run is for, "" for none.
func runCardDetail(run store.WorkflowRun) string {
	if run.RelatedTaskKey == "" {
		return ""
	}
	if run.RelatedTaskTitle == "" {
		return "For " + run.RelatedTaskKey
	}
	return "For " + run.RelatedTaskKey + ": " + run.RelatedTaskTitle
}

func (a *WorkflowAttentionAdapter) collectRunStates(run store.WorkflowRun, view *store.WorkflowRunView) []workflowAttentionState {
	var states []workflowAttentionState
	for _, step := range view.Steps {
		if state, ok := stoppedStepState(run, step); ok {
			states = append(states, state)
		}
	}
	for _, attempt := range view.Attempts {
		if state, ok := waitingAttemptState(run, view, attempt); ok {
			states = append(states, state)
		}
	}
	return states
}

// stoppedStepState is the item of a step that stopped until the operator
// acts: manual, paused after a failure, or the failure holding a failed run.
func stoppedStepState(run store.WorkflowRun, step store.WorkflowStep) (workflowAttentionState, bool) {
	state := workflowAttentionState{runID: run.ID, stepID: step.Path, runTitle: run.WorkflowTitle, taskID: run.TaskID}
	if step.Moot {
		return state, false
	}
	switch step.Status {
	case "waiting_manual":
		state.kind, state.revision = "manual", fmt.Sprintf("manual:%s:%s", step.Path, step.Status)
		state.reason = "Manual action required: " + step.Title
		state.action = AttentionAction{ID: "trigger", Label: "Trigger", Kind: "execute", RequiresConfirm: true}
		if step.ExecutorType == "worktree.remove" {
			state.action.Confirmation = "Remove the worktree? It is not removed by force."
		}
	case WorkflowStepPaused:
		state.kind, state.revision = "paused", fmt.Sprintf("paused:%s:%d", step.Path, step.LatestAttempt)
		state.reason = pausedReason(step)
		state.action = AttentionAction{ID: PausedRetry, Label: "Retry", Kind: "execute"}
		state.more = []AttentionAction{
			{ID: PausedSkip, Label: "Skip", Kind: "execute", RequiresConfirm: true, Confirmation: "Skip the step? Its outputs are missing, and the run goes on."},
			{ID: PausedStop, Label: "Stop", Kind: "execute", RequiresConfirm: true, Confirmation: "Stop the run?"},
		}
	case "failed":
		state.kind, state.revision = "failed", fmt.Sprintf("failed:%s:%s", step.Path, step.Status)
		state.reason = "Step failed: " + step.Title
		state.action = AttentionAction{ID: "retry", Label: "Retry", Kind: "execute", RequiresConfirm: true}
		return state, holdsFailedRun(run, step)
	default:
		return state, false
	}
	return state, true
}

// holdsFailedRun says whether a failed step is the failure holding a failed
// run. A failed step of a run that goes on was continued: only this one
// needs the operator, and only it can be retried. A loop's pass's failed
// step is its loop's failure, which Retry is on (LEG-490).
func holdsFailedRun(run store.WorkflowRun, step store.WorkflowStep) bool {
	return run.Status == "failed" && step.ParentPath == "" && step.Path == run.CurrentStepID
}

// waitingAttemptState is the item of an attempt that waits and needs the
// operator.
func waitingAttemptState(run store.WorkflowRun, view *store.WorkflowRunView, attempt store.WorkflowStepAttempt) (workflowAttentionState, bool) {
	if !attempt.NeedsAttention {
		return workflowAttentionState{}, false
	}
	switch attempt.Status {
	case WorkflowStepWaiting:
		return serviceWaitState(run, view, attempt), true
	case "waiting_agent":
		return agentWaitState(run, attempt), true
	}
	return workflowAttentionState{}, false
}

// serviceWaitState is the item of a step waiting on its service: a merge,
// a gate, or a review loop stuck, waiting for an author that will not move
// it alone, held by its brief, or its steward held or its approval
// dismissed.
func serviceWaitState(run store.WorkflowRun, view *store.WorkflowRunView, attempt store.WorkflowStepAttempt) workflowAttentionState {
	switch details := view.Details[attempt.Path].(type) {
	case MergeWait:
		if attempt.ExecutorType == PRWaitStepType {
			return mergeWaitState(run, attempt, details)
		}
	case ReviewBriefGateDetails:
		return waitingState(run, attempt, details)
	}
	if attempt.ExecutorType == workflowengine.GateStepType {
		return gateState(run, attempt)
	}
	return waitingState(run, attempt, ReviewBriefGateDetails{})
}

// agentWaitState is the item of a step whose agent asks, or has stopped
// before the step is done.
func agentWaitState(run store.WorkflowRun, attempt store.WorkflowStepAttempt) workflowAttentionState {
	if attempt.AgentActivity == store.ActivityWaiting {
		return agentAsksState(run, attempt)
	}
	return workflowAttentionState{
		runID: run.ID, stepID: attempt.Path, kind: "waiting_agent",
		revision: fmt.Sprintf("agent:%s:%s:%d", attempt.Path, attempt.Status, attempt.AttemptNumber),
		runTitle: run.WorkflowTitle, taskID: run.TaskID,
		reason: attempt.AttentionReason,
		action: AttentionAction{ID: "prompt", Label: "Prompt to continue", Kind: "execute"},
	}
}

// agentAsksState is the item of a step's agent that waits for the operator's
// answer: Open agent, on the agent's own task.
func agentAsksState(run store.WorkflowRun, attempt store.WorkflowStepAttempt) workflowAttentionState {
	taskID := attempt.TaskID
	if taskID == "" {
		taskID = run.TaskID
	}
	return workflowAttentionState{
		runID: run.ID, stepID: attempt.Path, kind: "asks", signal: AttentionSignalWorkflowAgentAsks,
		revision: fmt.Sprintf("asks:%s:%d", attempt.Path, attempt.AttemptNumber),
		runTitle: run.WorkflowTitle, taskID: taskID,
		reason: attempt.AttentionReason,
		action: AttentionAction{ID: "open_agent", Label: "Open agent", Kind: "navigate", Href: agentHref(taskID, run.ID)},
		more:   []AttentionAction{{ID: "prompt", Label: "Prompt to continue", Kind: "execute"}},
	}
}

// waitingState is the item of a step waiting on its service that needs the
// operator, with the actions it offers, the first the primary. A step that
// names no signal offers another_pass first, and is stuck when it offers
// end.
// A human gate's item is its brief: its title, and Open brief.
func waitingState(run store.WorkflowRun, attempt store.WorkflowStepAttempt, brief ReviewBriefGateDetails) workflowAttentionState {
	ids, kind := attempt.AttentionActions, "author"
	if attempt.AttentionSignal == "" {
		ids = append([]string{ReviewLoopActionAnotherPass}, ids...)
		if slices.Contains(ids, ReviewLoopActionEnd) {
			kind = "waiting"
		}
	}
	state := workflowAttentionState{
		runID: run.ID, stepID: attempt.Path, kind: kind, signal: attempt.AttentionSignal,
		revision: fmt.Sprintf("waiting:%s:%d:%s", attempt.Path, attempt.AttemptNumber, attempt.AttentionReason),
		runTitle: run.WorkflowTitle, taskID: run.TaskID,
		reason: attempt.AttentionReason,
	}
	for i, id := range ids {
		action := waitingAction(id, attempt.AttentionSteward)
		if i == 0 {
			state.action = action
			continue
		}
		state.more = append(state.more, action)
	}
	if brief.URL != "" {
		state.title = brief.Title
		state.revision += ":" + brief.BriefID
		state.prepend(AttentionAction{ID: "open_brief", Label: "Open brief", Kind: "navigate", Href: brief.URL})
	}
	return state
}

// prepend makes action the state's first, unless it has none.
func (s *workflowAttentionState) prepend(action AttentionAction) {
	if s.action.ID != "" {
		s.more = append([]AttentionAction{s.action}, s.more...)
	}
	s.action = action
}

// actions are the item's: Open run, then the state's own, the first of which
// is the primary (Open run is, for an item with nothing else).
func (s workflowAttentionState) actions() []AttentionAction {
	open := AttentionAction{ID: "open", Label: "Open run", Kind: "navigate"}
	if s.action.ID == "" {
		open.Intent = "primary"
		return []AttentionAction{open}
	}
	first := s.action
	first.Intent = "primary"
	return append([]AttentionAction{open, first}, s.more...)
}

// waitingAction is how an item offers a waiting step's action. End asks
// first, in a steward's words when the loop is stewarded: it ends the
// steward (outcome ended), not a stuck review (outcome stuck).
func waitingAction(id string, steward bool) AttentionAction {
	switch id {
	case ReviewLoopActionAnotherPass:
		return AttentionAction{ID: id, Label: "Run another pass", Kind: "execute"}
	case ReviewLoopActionWatchAgain:
		return AttentionAction{ID: id, Label: "Watch again", Kind: "execute"}
	case ReviewLoopActionStopWatching:
		return AttentionAction{ID: id, Label: "Stop watching", Kind: "execute"}
	case ReviewLoopActionMessage:
		return AttentionAction{ID: id, Label: "Message the author", Kind: "execute", RequiresText: true}
	case ReviewLoopActionEnd:
		if steward {
			return AttentionAction{ID: id, Label: "End", Kind: "execute", RequiresConfirm: true,
				Confirmation: StewardEndConfirmation}
		}
		return AttentionAction{ID: id, Label: "End", Kind: "execute", RequiresConfirm: true,
			Confirmation: "End the review loop as stuck? The run goes on to its next step."}
	}
	return AttentionAction{ID: id, Label: id, Kind: "execute"}
}

// StewardEndConfirmation is what End asks of a stewarded loop.
const StewardEndConfirmation = "End the steward? The review loop ends with outcome ended: nothing watches the pull requests after, " +
	"legato-reviews' approval stays on GitHub as it is, and the run goes on to its next step."

// notices are the items of the executors' notices (a steward that ended
// idle): Open run only, until the operator dismisses one or it goes.
func (a *WorkflowAttentionAdapter) notices(ctx context.Context) []AttentionInput {
	source, ok := a.workflows.(interface {
		Notices(ctx context.Context) []WorkflowNotice
	})
	if !ok {
		return nil
	}
	var items []AttentionInput
	for _, n := range source.Notices(ctx) {
		item := AttentionInput{
			SignalKind: n.Signal, SourceKey: n.RunID + ":" + n.StepID, SourceRevision: n.Revision,
			Title: n.Title, Reason: n.Reason, Category: "workflow", Urgency: "normal",
			Navigation: AttentionNavigation{Kind: "workflow_run", Target: n.RunID},
			Actions:    []AttentionAction{{ID: "open", Label: "Open run", Kind: "navigate", Intent: "primary"}},
		}
		if view, err := a.workflows.Show(ctx, n.RunID); err == nil {
			item.TaskID, item.Detail = view.Run.TaskID, runCardDetail(view.Run)
		}
		items = append(items, item)
	}
	return items
}

func (a *WorkflowAttentionAdapter) Execute(ctx context.Context, request AttentionActionRequest) error {
	runID, stepID, ok := splitWorkflowSourceKey(request.SourceKey)
	if !ok {
		return fmt.Errorf("invalid workflow attention source key %q", request.SourceKey)
	}
	switch request.ActionID {
	case "trigger":
		// Never by force, which only the run's own control offers: confirmed
		// says no more than that the operator meant the press.
		_, err := a.workflows.TriggerStep(ctx, runID, stepID, false)
		return err
	case "retry":
		_, err := a.workflows.Retry(ctx, runID, stepID, false)
		return err
	case "prompt":
		_, err := a.workflows.PromptStep(ctx, runID, stepID)
		return err
	case "another_pass", "end", "message", ReviewLoopActionWatchAgain, ReviewLoopActionStopWatching, PausedSkip, PausedStop:
		_, err := a.workflows.StepAction(ctx, runID, stepID, request.ActionID, request.Text)
		return err
	case "resume_agent":
		_, err := a.workflows.ResumeAgent(ctx, runID, request.Text)
		return err
	default:
		if strings.HasPrefix(request.ActionID, gateChoicePrefix) {
			_, err := a.workflows.StepAction(ctx, runID, stepID, request.ActionID, request.Text)
			return err
		}
		return fmt.Errorf("unsupported workflow attention action %q", request.ActionID)
	}
}

// gateState is a gate's item: its question, and an action for each option
// (Stop asks first).
func gateState(run store.WorkflowRun, attempt store.WorkflowStepAttempt) workflowAttentionState {
	var actions []AttentionAction
	for _, id := range attempt.AttentionActions {
		option := strings.TrimPrefix(id, gateChoicePrefix)
		action := AttentionAction{ID: id, Label: option, Kind: "execute"}
		if strings.EqualFold(option, workflowengine.GateStop) {
			action.RequiresConfirm, action.Confirmation = true, "Stop the run?"
		}
		actions = append(actions, action)
	}
	state := workflowAttentionState{
		runID: run.ID, stepID: attempt.Path, kind: "gate",
		revision: fmt.Sprintf("gate:%s:%d", attempt.Path, attempt.AttemptNumber),
		runTitle: run.WorkflowTitle, title: attempt.AttentionReason, taskID: run.TaskID,
		reason: run.WorkflowTitle + " asks you to choose",
	}
	if len(actions) > 0 {
		state.action, state.more = actions[0], actions[1:]
	}
	return state
}

// mergeWaitState is a waiting merge's item, on the card: Open PR, and
// Resume agent with a macro (Send a macro while the agent runs, with Open
// agent beside it); Open agent alone while the agent waits on the operator.
func mergeWaitState(run store.WorkflowRun, attempt store.WorkflowStepAttempt, wait MergeWait) workflowAttentionState {
	taskID := wait.TaskID
	if taskID == "" {
		taskID = run.TaskID
	}
	var more []AttentionAction
	if wait.TaskID != "" {
		switch wait.Agent {
		case "":
			more = append(more, AttentionAction{ID: "resume_agent", Label: "Resume agent", Kind: "execute", Picks: AttentionPicksMacro})
		case "running":
			more = append(more, AttentionAction{ID: "resume_agent", Label: "Send a macro", Kind: "execute", Picks: AttentionPicksMacro})
		}
		if wait.Agent != "" {
			more = append(more, AttentionAction{ID: "open_agent", Label: "Open agent", Kind: "navigate", Href: agentHref(wait.TaskID, run.ID)})
		}
	}
	if wait.BriefURL != "" {
		more = append([]AttentionAction{{ID: "open_brief", Label: "Open brief", Kind: "navigate", Href: wait.BriefURL}}, more...)
	}
	return workflowAttentionState{
		runID: run.ID, stepID: attempt.Path, kind: "merge",
		revision: wait.revision(attempt),
		runTitle: run.WorkflowTitle, title: wait.Title(), taskID: taskID,
		reason: wait.Reason(),
		action: AttentionAction{ID: "open_pr", Label: "Open PR", Kind: "navigate", Href: wait.URL},
		more:   more,
	}
}

func splitWorkflowSourceKey(sourceKey string) (runID, stepID string, ok bool) {
	for i := 0; i < len(sourceKey); i++ {
		if sourceKey[i] == ':' {
			return sourceKey[:i], sourceKey[i+1:], true
		}
	}
	return "", "", false
}
