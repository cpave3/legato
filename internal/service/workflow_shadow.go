package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// Shadow modes (LEG-917, spec LEG-905 § Shadow). In a run an eval started
// (a trial: store.TrialShadow or store.TrialPure, which a child run
// inherits), each step follows its executor's declared mode. A run that is
// no trial runs every step as it always has.

// ShadowMode is what a step does in a trial.
type ShadowMode string

const (
	// ShadowReal runs the step as in any run: a read, or a change to
	// something the trial owns.
	ShadowReal ShadowMode = "real"
	// ShadowCapture sends nothing: the step records a captured effect (what
	// it would have sent) and gives stand-ins for its outputs.
	ShadowCapture ShadowMode = "capture"
	// ShadowRefuse fails the step, naming its type: it has no safe form in
	// a trial.
	ShadowRefuse ShadowMode = "refuse"
)

// ShadowDeclaration is a step type's declared shadow mode.
type ShadowDeclaration struct {
	// Mode is the step's mode on what the trial owns, or when it names no
	// card.
	Mode ShadowMode
	// CardFields are the with fields that may name a card. When one names
	// a card the trial does not own, Foreign is the mode instead.
	CardFields []string
	Foreign    ShadowMode
	// Reason says why a refused step is refused.
	Reason string
	// Pure, when set, is the step's mode in a pure trial instead of Mode:
	// the review loop steps run for real on a pure trial's fixture
	// (LEG-1088), and stay refused in a shadow.
	Pure ShadowMode
}

// shadowDeclarations is where every executor declares its shadow mode, by
// step type. A step type missing here is refused in a trial, and
// TestEveryWorkflowExecutorDeclaresAShadowMode fails until it is declared.
var shadowDeclarations = map[string]ShadowDeclaration{
	// Reads run for real.
	"task.context":                     {Mode: ShadowReal},
	"task.working_dir.resolve":         {Mode: ShadowReal},
	workflowengine.TicketsListStepType: {Mode: ShadowReal},
	workflowengine.TasksListStepType:   {Mode: ShadowReal},
	KnowledgeReadStepType:              {Mode: ShadowReal},
	KnowledgeSearchStepType:            {Mode: ShadowReal},
	PlanReadStepType:                   {Mode: ShadowReal},
	ChatThreadStepType:                 {Mode: ShadowReal},
	PRWaitStepType:                     {Mode: ShadowReal},
	ReviewConfirmStepType:              {Mode: ShadowReal},
	"repo.ensure":                      {Mode: ShadowReal},
	// A command runs sandboxed, with no network or credential, on a clone
	// it throws away: its only effects are its outputs (LEG-1033).
	workflowengine.CommandRunStepType:  {Mode: ShadowReal},
	workflowengine.WorkflowRunStepType: {Mode: ShadowReal}, // the child inherits the trial
	// Agents run contained, on what the trial owns only.
	"agent.run":          {Mode: ShadowReal, CardFields: []string{"task", "on"}, Foreign: ShadowRefuse, Reason: "its agent would work on a card the trial does not own"},
	"agent.message":      {Mode: ShadowReal, CardFields: []string{"task"}, Foreign: ShadowRefuse, Reason: "it would message the agent of a card the trial does not own"},
	"agent.dispatch":     {Mode: ShadowReal, CardFields: []string{"task"}, Foreign: ShadowRefuse, Reason: "it would message or start the agent of a card the trial does not own"},
	"agent.stop":         {Mode: ShadowReal, CardFields: []string{"task"}, Foreign: ShadowRefuse, Reason: "it would stop the agent of a card the trial does not own"},
	AgentCompactStepType: {Mode: ShadowReal, CardFields: []string{"task"}, Foreign: ShadowRefuse, Reason: "it would compact the agent of a card the trial does not own"},
	// Board steps change the trial's own task, and are captured on any
	// other card.
	"task.move":         {Mode: ShadowReal, CardFields: []string{"task"}, Foreign: ShadowCapture},
	"task.note":         {Mode: ShadowReal, CardFields: []string{"task"}, Foreign: ShadowCapture},
	"task.metadata.set": {Mode: ShadowReal, CardFields: []string{"task"}, Foreign: ShadowCapture},
	// What reaches people or other systems is captured.
	ChatSendStepType:                    {Mode: ShadowCapture},
	ChatReactionAddStepType:             {Mode: ShadowCapture},
	ChatReactionRemoveStepType:          {Mode: ShadowCapture},
	TicketCreateStepType:                {Mode: ShadowCapture},
	TicketCommentStepType:               {Mode: ShadowCapture},
	TicketUpdateStepType:                {Mode: ShadowCapture},
	BurnliteCloseStepType:               {Mode: ShadowCapture},
	workflowengine.TicketImportStepType: {Mode: ShadowCapture},
	// The rest has no safe form in v1.
	KnowledgeWriteStepType:                {Mode: ShadowRefuse, Reason: "it would write the knowledge base"},
	PlanPublishStepType:                   {Mode: ShadowRefuse, Reason: "it would publish a plan for the operator"},
	"learning.packet.prepare":             {Mode: ShadowRefuse, Reason: "Learn takes no evidence from a trial"},
	"learning.proposals.submit":           {Mode: ShadowRefuse, Reason: "Learn takes no proposals from a trial"},
	"github.pr.prepare":                   {Mode: ShadowRefuse, Reason: "it would make a worktree and link the task to a pull request"},
	ReviewPassesStepType:                  {Mode: ShadowRefuse, Reason: "it would review a pull request on GitHub"},
	ReviewOpenStepType:                    {Mode: ShadowRefuse, Pure: ShadowReal, Reason: "it would open a review loop"},
	ReviewPassStepType:                    {Mode: ShadowRefuse, Pure: ShadowReal, Reason: "it would post a review pass"},
	ReviewWaitStepType:                    {Mode: ShadowRefuse, Pure: ShadowReal, Reason: "it would wait on a review loop"},
	ReviewCloseStepType:                   {Mode: ShadowRefuse, Pure: ShadowReal, Reason: "it would close a review loop"},
	ReviewReadyStepType:                   {Mode: ShadowRefuse, Pure: ShadowReal, Reason: "it would mark a pull request ready"},
	ReviewBriefStepType:                   {Mode: ShadowRefuse, Reason: "it would brief a review"},
	workflowengine.RefineOpenStepType:     {Mode: ShadowRefuse, Reason: "refine is not run in a trial"},
	workflowengine.RefineDraftStepType:    {Mode: ShadowRefuse, Reason: "refine is not run in a trial"},
	workflowengine.RefineCritiqueStepType: {Mode: ShadowRefuse, Reason: "refine is not run in a trial"},
	workflowengine.RefineAnswerStepType:   {Mode: ShadowRefuse, Reason: "refine is not run in a trial"},
	workflowengine.RefineCloseStepType:    {Mode: ShadowRefuse, Reason: "refine is not run in a trial"},
	workflowengine.GateStepType:           {Mode: ShadowRefuse, Reason: "it would ask the operator"},
	workflowengine.HandoffAgentStepType:   {Mode: ShadowRefuse, Reason: "it would start a handed-off task's agent"},
	"agent.interview":                     {Mode: ShadowRefuse, Reason: "it would interview an agent for Learn"},
	"worktree.remove":                     {Mode: ShadowRefuse, Reason: "it would remove a worktree"},
	"file.remove":                         {Mode: ShadowRefuse, Reason: "it would remove a file"},
	"chimera.session.remove":              {Mode: ShadowRefuse, Reason: "it would remove a Chimera session"},
}

// ShadowDeclarationOf is a step type's declared shadow mode; ok is false
// for a type that declares none, which a trial refuses.
func ShadowDeclarationOf(stepType string) (ShadowDeclaration, bool) {
	declaration, ok := shadowDeclarations[stepType]
	return declaration, ok
}

// WorkflowStepShadowRefused is the code of a step a trial refused.
const WorkflowStepShadowRefused = "shadow_refused"

// StandInPrefix opens a stand-in: what a captured step gives in place of an
// ID it would have had, captured:<run>/<step path>.
const StandInPrefix = "captured:"

// StandIn is the stand-in for what a run's step at path captured.
func StandIn(runID, path string) string { return StandInPrefix + runID + "/" + path }

// ParseStandIn reads a stand-in back: the run and step path of the
// captured effect it stands for.
func ParseStandIn(value string) (runID, path string, ok bool) {
	rest, found := strings.CutPrefix(strings.TrimSpace(value), StandInPrefix)
	if !found {
		return "", "", false
	}
	runID, path, found = strings.Cut(rest, "/")
	if !found || runID == "" || path == "" {
		return "", "", false
	}
	return runID, path, true
}

// StartTrial starts a run as an eval's trial (store.TrialShadow or
// store.TrialPure): its steps, and its children's, follow their shadow
// modes.
func (s *WorkflowService) StartTrial(ctx context.Context, definition *workflowengine.Definition, rawInputs map[string]string, mode string) (*store.WorkflowRunView, error) {
	if mode != store.TrialShadow && mode != store.TrialPure {
		return nil, fmt.Errorf("trial mode must be %s or %s, not %q", store.TrialShadow, store.TrialPure, mode)
	}
	return s.StartEvalRun(ctx, definition, rawInputs, EvalRunOptions{TrialMode: mode})
}

// startStep starts a step with its executor: as it is in a run that is no
// trial, else as its shadow mode says.
func (s *WorkflowService) startStep(ctx context.Context, run store.WorkflowRun, step ResolvedWorkflowStep) (WorkflowExecutionResult, error) {
	executor := s.executors[step.Type]
	if run.TrialMode == "" {
		return executor.Start(ctx, step)
	}
	declaration, ok := ShadowDeclarationOf(step.Type)
	if !ok {
		return WorkflowExecutionResult{}, &WorkflowStepError{Code: WorkflowStepShadowRefused,
			Message: fmt.Sprintf("%s declares no shadow mode, so a %s run refuses it", step.Type, run.TrialMode)}
	}
	if step.Variant != nil && step.Variant.Variant.Session != nil {
		if run.TrialMode != store.TrialPure {
			return WorkflowExecutionResult{}, trialSpawnError(run.TrialMode, fmt.Errorf("controlled session requires a pure trial"))
		}
		if err := workflowengine.CheckSessionStep(workflowengine.Step{Type: step.Type, Outputs: step.Outputs, WaitFor: step.WaitFor, With: step.With}); err != nil {
			return WorkflowExecutionResult{}, trialSpawnError(run.TrialMode, err)
		}
	}
	if err := s.placeInTrialWorld(ctx, run, &step); err != nil {
		return WorkflowExecutionResult{}, err
	}
	ctx, err := s.bindTrialKnowledge(ctx, run, step)
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	mode := declaration.Mode
	if run.TrialMode == store.TrialPure && declaration.Pure != "" {
		mode = declaration.Pure
	}
	if err := s.placeReviewInTrialWorld(ctx, run, &step); err != nil {
		return WorkflowExecutionResult{}, err
	}
	for _, field := range declaration.CardFields {
		owned, err := s.trialOwns(ctx, run, step.With[field])
		if err != nil {
			return WorkflowExecutionResult{}, err
		}
		if !owned {
			mode = declaration.Foreign
			break
		}
	}
	switch mode {
	case ShadowReal:
		if result, answered, err := s.readStandIn(ctx, step); answered || err != nil {
			return result, err
		}
		return executor.Start(ctx, step)
	case ShadowCapture:
		return s.captureStep(ctx, executor, step)
	default:
		reason := declaration.Reason
		if reason == "" {
			reason = "it has no safe form in a trial"
		}
		return WorkflowExecutionResult{}, &WorkflowStepError{Code: WorkflowStepShadowRefused,
			Message: fmt.Sprintf("%s is refused in a %s run: %s", step.Type, run.TrialMode, reason)}
	}
}

// trialOwns says whether a with field's value names something the trial
// owns: nothing (no card, or on: run), the task of its run or of a run it
// was called from, or a task an eval marked (a fixture's, a shadow's). A
// stand-in, or any other card, is not the trial's.
func (s *WorkflowService) trialOwns(ctx context.Context, run store.WorkflowRun, value any) (bool, error) {
	if value == nil {
		return true, nil
	}
	if text, ok := value.(string); ok && (strings.TrimSpace(text) == "" || strings.TrimSpace(text) == "run") {
		return true, nil
	}
	taskID, err := workflowTaskID(value)
	if err != nil {
		// Not a card the step could act on: the executor fails it as it
		// would in any run.
		return true, nil
	}
	if _, _, standIn := ParseStandIn(taskID); standIn {
		return false, nil
	}
	for current := run; ; {
		if current.TaskID == taskID {
			return true, nil
		}
		if current.ParentRunID == "" {
			break
		}
		parent, err := s.store.GetWorkflowRun(ctx, current.ParentRunID)
		if err != nil {
			return false, fmt.Errorf("reading the run %s was called from: %w", current.ParentRunID, err)
		}
		current = parent.Run
	}
	marked, err := IsEval(ctx, s.store, taskID)
	if err != nil {
		return false, fmt.Errorf("reading task %s: %w", taskID, err)
	}
	return marked, nil
}

// shadowCapture is what a captured step would have sent (Payload) and to
// whom (Provider), and the outputs it gives in its place.
type shadowCapture struct {
	Provider string
	Payload  map[string]any
	Outputs  map[string]any
}

// shadowCapturer is an executor whose capture is its own: it reads for
// real what it may (ticket.update reads the ticket) or names its provider.
// It must change nothing.
type shadowCapturer interface {
	captureShadow(ctx context.Context, step ResolvedWorkflowStep) (shadowCapture, error)
}

// captureStep records a captured effect for the step and gives its
// stand-in outputs. The executor's Start is never called.
func (s *WorkflowService) captureStep(ctx context.Context, executor WorkflowExecutor, step ResolvedWorkflowStep) (WorkflowExecutionResult, error) {
	var captured shadowCapture
	if capturer, ok := executor.(shadowCapturer); ok {
		var err error
		if captured, err = capturer.captureShadow(ctx, step); err != nil {
			return WorkflowExecutionResult{}, err
		}
	} else {
		captured = defaultCapture(step)
	}
	if captured.Payload == nil {
		captured.Payload = step.With
	}
	payload, err := json.Marshal(captured.Payload)
	if err != nil {
		return WorkflowExecutionResult{}, fmt.Errorf("recording what %s would have sent: %w", step.Type, err)
	}
	if err := s.store.CaptureWorkflowStepEffect(ctx, store.WorkflowStepEffect{RunID: step.RunID, Path: step.StepID, Effect: step.Type,
		AttemptID: step.AttemptID, Provider: captured.Provider, Payload: string(payload)}); err != nil {
		return WorkflowExecutionResult{}, fmt.Errorf("recording what %s would have sent: %w", step.Type, err)
	}
	if captured.Outputs == nil {
		captured.Outputs = map[string]any{}
	}
	return WorkflowExecutionResult{Status: "succeeded", Outputs: captured.Outputs}, nil
}

// defaultCapture is a captured step's provider and stand-in outputs, read
// from its with alone.
func defaultCapture(step ResolvedWorkflowStep) shadowCapture {
	standIn := StandIn(step.RunID, step.StepID)
	text := func(key string) string {
		value, _ := step.With[key].(string)
		return strings.TrimSpace(value)
	}
	orStandIn := func(value string) string {
		if value == "" {
			return standIn
		}
		return value
	}
	switch step.Type {
	case ChatSendStepType:
		return shadowCapture{Provider: text("bot"), Outputs: map[string]any{
			"message_id": standIn, "channel": text("channel"), "thread_id": orStandIn(text("thread_id"))}}
	case ChatReactionAddStepType, ChatReactionRemoveStepType:
		return shadowCapture{Provider: text("bot"), Outputs: map[string]any{"ok": true}}
	case TicketCreateStepType:
		return shadowCapture{Provider: text("provider"), Outputs: map[string]any{
			"key": standIn, "url": "", "id": standIn, "provider": text("provider"), "created": true, "warnings": []string{}}}
	case TicketCommentStepType:
		return shadowCapture{Provider: text("provider"), Outputs: map[string]any{"url": "", "id": standIn, "key": text("key")}}
	case TicketUpdateStepType:
		return shadowCapture{Provider: text("provider"), Outputs: map[string]any{
			"key": text("key"), "url": "", "status": text("status"), "assignee": text("assignee"), "changed": true, "warnings": []string{}}}
	case BurnliteCloseStepType:
		return shadowCapture{Provider: BurnliteIntegration, Outputs: map[string]any{"key": standIn, "closed": true, "skipped": false}}
	case workflowengine.TicketImportStepType:
		return shadowCapture{Provider: text("provider"), Outputs: map[string]any{"task": standIn, "created": true, "restored": false}}
	case "task.note":
		return shadowCapture{Provider: "legato", Outputs: map[string]any{"note_id": standIn, "task_id": taskIDText(step.With["task"]), "skipped": false}}
	case "task.move", "task.metadata.set":
		return shadowCapture{Provider: "legato", Outputs: map[string]any{}}
	}
	return shadowCapture{Outputs: map[string]any{}}
}

// taskIDText is a with value's task ID, or "".
func taskIDText(value any) string {
	id, _ := workflowTaskID(value)
	return id
}

// readStandIn answers a real read step given a stand-in from what was
// captured, since the provider never saw it. answered is false when the
// step reads nothing captured.
func (s *WorkflowService) readStandIn(ctx context.Context, step ResolvedWorkflowStep) (WorkflowExecutionResult, bool, error) {
	var field string
	switch step.Type {
	case ChatThreadStepType:
		field = "thread_id"
	case "task.context":
		field = "task"
	default:
		return WorkflowExecutionResult{}, false, nil
	}
	value, _ := step.With[field].(string)
	if step.Type == "task.context" {
		value = taskIDText(step.With[field])
	}
	runID, path, ok := ParseStandIn(value)
	if !ok {
		return WorkflowExecutionResult{}, false, nil
	}
	effects, err := s.store.ListCapturedWorkflowStepEffects(ctx, runID)
	if err != nil {
		return WorkflowExecutionResult{}, true, err
	}
	for _, effect := range effects {
		if effect.Path != path {
			continue
		}
		var payload map[string]any
		_ = json.Unmarshal([]byte(effect.Payload), &payload)
		text := func(key string) string { v, _ := payload[key].(string); return v }
		switch step.Type {
		case ChatThreadStepType:
			message := map[string]any{"id": value, "author_id": "", "author_name": text("bot"), "at": effect.StartedAt.UTC().Format(time.RFC3339Nano),
				"text": text("text"), "forwarded": "", "forwarded_url": "", "parent": true, "from_bot": true}
			return WorkflowExecutionResult{Status: "succeeded", Outputs: map[string]any{
				"transcript": text("bot") + " (captured, not sent):\n" + text("text"), "messages": []any{message}, "count": 1}}, true, nil
		default:
			return WorkflowExecutionResult{Status: "succeeded", Outputs: map[string]any{
				"content": fmt.Sprintf("Captured %s (not sent): %s", effect.Effect, effect.Payload)}}, true, nil
		}
	}
	return WorkflowExecutionResult{}, true, &WorkflowStepError{Code: WorkflowStepShadowRefused,
		Message: fmt.Sprintf("%s reads %s, which no captured effect stands for", step.Type, value)}
}
