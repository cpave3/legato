package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// A worker's handoff workflows (LEG-722): workflows with a handoff trigger
// are processes a handed-off task can go through in place of the built-in
// one. The worker advertises them; a main names one, or none for the
// worker's default; accepting makes the card as always, then starts the run
// with the handoff's event instead of the agent. A worker with no default
// (or a handoff its default does not take) keeps the built-in process.

// HandoffFeatureWorkflow: a handoff may name the worker's workflow to run
// (workflow), and the advert lists them.
const HandoffFeatureWorkflow = "workflow"

// HandoffAdvertWorkflow is one handoff workflow a worker advertises.
type HandoffAdvertWorkflow struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	// Purposes are the purposes it takes; empty for every handoff.
	Purposes []string `json:"purposes"`
	// Inputs are the workflow inputs its trigger fills from the handoff.
	Inputs  []string `json:"inputs"`
	Default bool     `json:"default"`
}

// HandoffRunStart is a handoff workflow's run to start: the definition,
// the card and the handoff's event (event.* of its trigger's inputs).
type HandoffRunStart struct {
	Definition *workflowengine.Definition
	// Key is unique per handoff: one run per handoff.
	Key    string
	TaskID string
	Event  map[string]any
}

// HandoffWorkflowRuns is what the handoff side asks of the worker's
// workflows (WorkflowTriggerCoordinator).
type HandoffWorkflowRuns interface {
	// HandoffWorkflows are the workflows a handoff may name now.
	HandoffWorkflows(ctx context.Context) workflowengine.HandoffSet
	// StartHandoffRun starts a handoff's run, returning its ID, or why it
	// could not start.
	StartHandoffRun(ctx context.Context, start HandoffRunStart) (string, error)
	// CancelHandoffRun cancels a handoff's run when the handoff ends.
	CancelHandoffRun(ctx context.Context, runID, reason string) error
}

// SetWorkflows lets handoffs run the worker's handoff workflows.
func (s *HandoffWorkerService) SetWorkflows(runs HandoffWorkflowRuns) {
	s.advertMu.Lock()
	defer s.advertMu.Unlock()
	s.workflows = runs
}

func (s *HandoffWorkerService) workflowRuns() HandoffWorkflowRuns {
	s.advertMu.Lock()
	defer s.advertMu.Unlock()
	return s.workflows
}

// advertWorkflows lists the handoff workflows a main may name; never nil.
func (s *HandoffWorkerService) advertWorkflows(ctx context.Context) []HandoffAdvertWorkflow {
	out := []HandoffAdvertWorkflow{}
	runs := s.workflowRuns()
	if runs == nil {
		return out
	}
	set := runs.HandoffWorkflows(ctx)
	for _, d := range set.Workflows {
		out = append(out, HandoffAdvertWorkflow{Name: d.Name, Title: d.Title, Description: strings.TrimSpace(d.Description),
			Purposes: append([]string{}, d.On.Handoff.Purposes...), Inputs: d.On.Handoff.InputsRead(), Default: set.Default == d})
	}
	return out
}

// handoffWorkflow is the workflow a call runs: the one it names, which must
// be a handoff workflow of this worker that takes its purpose, else the
// default when that takes it; "" for the built-in process.
func (s *HandoffWorkerService) handoffWorkflow(ctx context.Context, call HandoffCall) (string, error) {
	runs := s.workflowRuns()
	var set workflowengine.HandoffSet
	if runs != nil {
		set = runs.HandoffWorkflows(ctx)
	}
	if call.Workflow == "" {
		if set.Default != nil && set.Default.On.Handoff.Accepts(call.Purpose) {
			return set.Default.Name, nil
		}
		return "", nil
	}
	for _, d := range set.Workflows {
		if d.Name != call.Workflow {
			continue
		}
		if !d.On.Handoff.Accepts(call.Purpose) {
			return "", handoffErr("workflow_purpose", "this worker's workflow %s takes only %s handoffs, not %s", d.Name, strings.Join(d.On.Handoff.Purposes, " and "), call.Purpose)
		}
		return d.Name, nil
	}
	names := make([]string, 0, len(set.Workflows))
	for _, d := range set.Workflows {
		names = append(names, d.Name)
	}
	known := "it has none"
	if len(names) > 0 {
		known = "it has " + strings.Join(names, ", ")
	}
	return "", handoffErr("unknown_workflow", "this worker has no handoff workflow %q (%s)", call.Workflow, known)
}

// handoffEvent is what a handoff's run reads as event.*: the handoff as the
// main sent it and this worker accepted it. Data, never instructions.
func (s *HandoffWorkerService) handoffEvent(ctx context.Context, h *store.Handoff) map[string]any {
	review := map[string]any{"enabled": false}
	if reader, ok := s.opts.Reviews.(interface {
		ReviewEvent(ctx context.Context, h *store.Handoff) map[string]any
	}); ok {
		review = reader.ReviewEvent(ctx, h)
	}
	account := ""
	if snapshot, err := handoffAccountSnapshot(h); err == nil && snapshot != nil {
		account = snapshot.Account
	}
	return map[string]any{
		"task": h.TaskID, "handoff_id": h.HandoffID, "repo": h.Repo, "branch": h.Branch, "base": h.Base, "kind": h.Kind,
		"purpose": h.Purpose, "agent_kind": h.AgentKind, "account": account, "review": review,
		"main": map[string]any{"name": h.MainName, "instance_id": h.MainInstanceID},
	}
}

// startWorkflow starts a pending handoff's workflow run in place of its
// agent; the failure says why it could not, "" when it started.
func (s *HandoffWorkerService) startWorkflow(ctx context.Context, h *store.Handoff) string {
	runs := s.workflowRuns()
	if runs == nil {
		return fmt.Sprintf("this worker cannot run the workflow %s: it runs no workflows", h.Workflow)
	}
	set := runs.HandoffWorkflows(ctx)
	var definition *workflowengine.Definition
	for _, d := range set.Workflows {
		if d.Name == h.Workflow {
			definition = d
		}
	}
	if definition == nil {
		return fmt.Sprintf("this worker no longer has the handoff workflow %s", h.Workflow)
	}
	runID, err := runs.StartHandoffRun(ctx, HandoffRunStart{Definition: definition, Key: h.MainInstanceID + "/" + h.HandoffID, TaskID: h.TaskID, Event: s.handoffEvent(ctx, h)})
	if runID != "" {
		// codeeval-ignore lost-errors/log-and-continue: the run is keyed by the handoff (Key), so a start again finds this run rather than starting another; h carries it for now
		if err := s.db.SetHandoffWorkflowRun(ctx, h.MainInstanceID, h.HandoffID, runID); err != nil {
			log.Printf("handoff %s: recording its run %s: %v", h.HandoffID, runID, err)
		}
		h.WorkflowRunID = runID
	}
	if err != nil {
		return fmt.Sprintf("the workflow %s did not start: %v", h.Workflow, err)
	}
	return ""
}

type keepHandoffAgentKey struct{}

// keepHandoffAgent marks a cancel that leaves the handoff's agent running:
// a main unpaired, whose tasks become ordinary cards here.
func keepHandoffAgent(ctx context.Context) context.Context {
	return context.WithValue(ctx, keepHandoffAgentKey{}, true)
}

func handoffAgentKept(ctx context.Context) bool {
	kept, _ := ctx.Value(keepHandoffAgentKey{}).(bool)
	return kept
}

// cancelWorkflow cancels the run of a handoff that ended, if it has one.
func (s *HandoffWorkerService) cancelWorkflow(ctx context.Context, h *store.Handoff) {
	if h.Workflow == "" {
		return
	}
	runID := h.WorkflowRunID
	if runID == "" {
		if now, err := s.db.GetHandoff(ctx, h.MainInstanceID, h.HandoffID); err == nil {
			runID = now.WorkflowRunID
		}
	}
	runs := s.workflowRuns()
	if runID == "" || runs == nil {
		return
	}
	if err := runs.CancelHandoffRun(ctx, runID, "the handoff from "+h.MainName+" ended"); err != nil {
		log.Printf("handoff %s: cancelling its run %s: %v", h.HandoffID, runID, err)
	}
}

// HandoffAgentStepType is the step that starts a handed-off task's agent
// in a handoff workflow.
const HandoffAgentStepType = workflowengine.HandoffAgentStepType

// HandoffAgentExecutor runs handoff.agent: the agent the built-in process
// starts (the brief, a clone on the handoff's branch, sandboxed and with
// its permission prompts off, its branches granted, the main's holder and
// account), in the card's main slot, with the step's completion contract
// after the brief. A step's prompt is added after the brief; it never
// replaces it. The agent stays when the step completes: the operator may
// talk to it before the task goes back.
type HandoffAgentExecutor struct {
	agents     workflowAgentRunner
	binaryPath string

	mu     sync.Mutex
	worker *HandoffWorkerService
}

// NewHandoffAgentExecutor is handoff.agent; the handoff worker is set once
// it is built (SetWorker), after the workflows.
func NewHandoffAgentExecutor(agents workflowAgentRunner, binaryPath string) *HandoffAgentExecutor {
	return &HandoffAgentExecutor{agents: agents, binaryPath: binaryPath}
}

// SetWorker gives the step the handoffs it starts agents for.
func (e *HandoffAgentExecutor) SetWorker(worker *HandoffWorkerService) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.worker = worker
}

func (e *HandoffAgentExecutor) handoffs() *HandoffWorkerService {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.worker
}

// SetHandoffWorker gives the run's handoff.agent steps the worker's
// handoffs.
func (s *WorkflowService) SetHandoffWorker(worker *HandoffWorkerService) {
	if e, ok := s.executors[HandoffAgentStepType].(*HandoffAgentExecutor); ok {
		e.SetWorker(worker)
	}
}

func (e *HandoffAgentExecutor) Type() string { return "handoff.agent" }

func (e *HandoffAgentExecutor) Start(ctx context.Context, step ResolvedWorkflowStep) (WorkflowExecutionResult, error) {
	taskID, err := workflowTaskID(step.With["task"])
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	worker := e.handoffs()
	if worker == nil {
		return WorkflowExecutionResult{}, fmt.Errorf("this Legato process takes no handoffs: handoff.agent runs in the Legato that accepted the handoff")
	}
	h, err := e.workflowHandoff(ctx, worker, taskID)
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	hooksOff, err := step.hookOffs()
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	opts, failure := worker.launchOptions(ctx, h, true)
	if failure != "" {
		return WorkflowExecutionResult{}, errors.New(failure)
	}
	opts.Start = StartHandoff
	brief := opts.Assignment
	if extra, _ := workflowString(step.With, "prompt", false); strings.TrimSpace(extra) != "" {
		brief += "\n## From this worker's workflow\n\n" + strings.TrimSpace(extra) + "\n"
	}
	opts.ChosenHooksOff = append(opts.ChosenHooksOff, hooksOff...)
	// The contract says the agent stays, as it does (Finish leaves it).
	contractStep := step
	contractStep.With = map[string]any{"keep_agent": true}
	opts.Assignment = buildWorkflowAssignment(brief, contractStep, e.binaryPath)
	opts.ExecutionKind, opts.AttributionTaskID = store.ExecutionWorkflowAgent, taskID
	opts.WorkflowRunID, opts.WorkflowAttemptID = step.RunID, step.AttemptID
	opts.ExtraEnv = map[string]string{
		"LEGATO_TASK_ID": taskID, "LEGATO_WORKFLOW_RUN_ID": step.RunID, "LEGATO_WORKFLOW_STEP_ID": step.StepID, "LEGATO_WORKFLOW_ATTEMPT_ID": step.AttemptID,
	}
	session, err := e.agents.SpawnWorkflowAgent(ctx, taskID, "", opts)
	if err != nil {
		return WorkflowExecutionResult{}, errors.New(startFailure(err))
	}
	worker.grant(ctx, h)
	worker.publish(events.EventHandoffChanged, taskID)
	return WorkflowExecutionResult{Status: "waiting_agent", AgentSession: session, TaskID: taskID}, nil
}

// workflowHandoff is the open handoff of a card a workflow runs, whose
// agent has not started.
func (e *HandoffAgentExecutor) workflowHandoff(ctx context.Context, worker *HandoffWorkerService, taskID string) (*store.Handoff, error) {
	h, err := worker.db.OpenHandoffForTask(ctx, taskID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && h.Workflow == "") {
		return nil, fmt.Errorf("task %s is no handoff run by a workflow: handoff.agent starts only a handed-off task's agent", taskID)
	}
	if err != nil {
		return nil, err
	}
	if checker, ok := e.agents.(interface {
		SlotHasAgent(ctx context.Context, taskID, slot string) bool
	}); ok && checker.SlotHasAgent(ctx, taskID, store.SlotMain) {
		return nil, fmt.Errorf("task %s already has an agent running", taskID)
	}
	return h, nil
}

// Cancel stops the card's agent: a cancelled run, a Return or Recall. A
// main unpaired leaves it at work on its ordinary card (keepHandoffAgent).
func (e *HandoffAgentExecutor) Cancel(ctx context.Context, attempt store.WorkflowStepAttempt) error {
	if attempt.TaskID == "" || handoffAgentKept(ctx) {
		return nil
	}
	if err := e.agents.KillAgent(ctx, attempt.TaskID); err != nil && !errors.Is(err, store.ErrNotFound) {
		log.Printf("handoff.agent: stopping %s: %v", attempt.TaskID, err)
	}
	return nil
}

// Finish leaves the agent: as the built-in process does, it stays for the
// operator until the task goes back.
func (e *HandoffAgentExecutor) Finish(context.Context, store.WorkflowStepAttempt) error { return nil }

// HandoffWorkflows are the workflows with a handoff trigger that is on.
func (c *WorkflowTriggerCoordinator) HandoffWorkflows(ctx context.Context) workflowengine.HandoffSet {
	var on []*workflowengine.Definition
	for _, d := range c.definitions().Definitions {
		if d.On.Handoff == nil {
			continue
		}
		if enabled, err := c.triggerEnabled(ctx, d, workflowengine.TriggerHandoff); err != nil || !enabled {
			continue
		}
		on = append(on, d)
	}
	return workflowengine.HandoffWorkflows(on)
}

// StartHandoffRun fires a handoff workflow's trigger for one handoff: one
// request per handoff, recorded with the others, and the run started at
// once. A handoff cannot wait: missing inputs, a run held or one that
// failed as it started is an error.
func (c *WorkflowTriggerCoordinator) StartHandoffRun(ctx context.Context, start HandoffRunStart) (string, error) {
	request, err := c.Fire(ctx, TriggerEvent{Definition: start.Definition, Kind: workflowengine.TriggerHandoff, Key: start.Key,
		Item: start.TaskID, TaskID: start.TaskID, Context: map[string]any{"event": start.Event}, At: c.clock()})
	if err == nil && request == nil {
		// Seen already: a start that began on this database before.
		request, err = c.handoffRequest(ctx, start)
	}
	if err != nil {
		return "", err
	}
	if err := handoffRequestStarted(request); err != nil {
		return request.RunID, err
	}
	view, err := c.store.GetWorkflowRun(ctx, request.RunID)
	if err == nil && view.Run.Status == "failed" {
		err = errors.New(view.Run.Error)
	}
	return request.RunID, err
}

// handoffRequest is the request a handoff's start made before, found by
// its event key.
func (c *WorkflowTriggerCoordinator) handoffRequest(ctx context.Context, start HandoffRunStart) (*store.WorkflowTriggerRequest, error) {
	request, err := c.store.GetTriggerEvent(ctx, start.Definition.Name, workflowengine.TriggerHandoff, start.Key)
	if errors.Is(err, store.ErrNotFound) {
		// Fire made no request and found none: the trigger is off.
		return nil, fmt.Errorf("its handoff trigger is switched off")
	}
	return request, err
}

// handoffRequestStarted says why a handoff's request started no run: a
// handoff cannot wait for inputs or the operator.
func handoffRequestStarted(request *store.WorkflowTriggerRequest) error {
	switch {
	case request.Status == "started":
		return nil
	case request.Status == "waiting_input":
		return fmt.Errorf("it needs inputs the handoff does not give: %s", request.MissingInputsJSON)
	case request.Error != "":
		return errors.New(request.Error)
	}
	return fmt.Errorf("its request is %s", request.Status)
}

// CancelHandoffRun cancels a handoff's run, unless it has ended already.
func (c *WorkflowTriggerCoordinator) CancelHandoffRun(ctx context.Context, runID, reason string) error {
	view, err := c.store.GetWorkflowRun(ctx, runID)
	if err != nil {
		return err
	}
	switch view.Run.Status {
	case "succeeded", "failed", "cancelled", "stopped":
		return nil
	}
	_, err = c.workflows.Cancel(ctx, runID, reason)
	return err
}
