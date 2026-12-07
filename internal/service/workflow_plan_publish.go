package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// PlanPublishStepType is plan.publish (LEG-766; workflowengine.PlanPublishStepType): a Markdown file published
// as the next revision of a named plan on a task. With approval none the
// step succeeds at once; with required it waits on the plan (WorkflowStep-
// Waiting), and the host's plan-publish loop (StartPlanPublishLoop) settles
// it from the operator's verdict.
const PlanPublishStepType = "plan.publish"

// planPublishMessageTag opens every message the step sends the author.
const planPublishMessageTag = "[legato plan] "

// PlanPublisher is what plan.publish needs of the plan service.
type PlanPublisher interface {
	Publish(ctx context.Context, in PlanPublishInput) (*PlanPublished, error)
	Resolve(ctx context.Context, taskID, name string) (*store.Plan, error)
}

// planPublishAgents is what plan.publish needs of the agents: the author's,
// told when changes are requested.
type planPublishAgents interface {
	AgentSessionInSlot(ctx context.Context, taskID, slot string) (*store.AgentSession, error)
	ResumeAgentInSlot(ctx context.Context, taskID, slot string) (*store.AgentSession, error)
	PromptAgent(ctx context.Context, agentID, prompt string) error
}

// planPublishRuns reads a run, for the file outputs a step may publish.
type planPublishRuns interface {
	GetWorkflowRun(ctx context.Context, runID string) (*store.WorkflowRunView, error)
}

// PlanPublishExecutor is plan.publish.
type PlanPublishExecutor struct {
	plans      PlanPublisher
	runs       planPublishRuns
	agents     planPublishAgents
	binaryPath string
	mu         sync.Mutex
	// told is the revision each waiting attempt's author was last told of
	// changes requested on, so that it is told once per revision. A restart
	// forgets it, and the author is told again.
	told map[string]int
}

// NewPlanPublishExecutor makes plan.publish. runs reads a run's file
// outputs: body_path must be one of them. agents may be nil: a step with an
// author then cannot tell it of changes, and says so.
func NewPlanPublishExecutor(plans PlanPublisher, runs planPublishRuns, agents planPublishAgents, binaryPath string) *PlanPublishExecutor {
	return &PlanPublishExecutor{plans: plans, runs: runs, agents: agents, binaryPath: binaryPath, told: map[string]int{}}
}

// managedOutput refuses a body_path that is not one of the run's file
// outputs (managedRunOutput).
//
// It returns the folder the document's images are files of: the folder in
// the producing step's working directory the file was collected from (the
// collector copies the Markdown alone), else the copy's own folder.
func (e *PlanPublishExecutor) managedOutput(ctx context.Context, runID, path string) (dir, root string, err error) {
	if e.runs == nil {
		return "", "", errors.New("plan.publish needs the run's file outputs, which this Legato was not given")
	}
	view, artifact, err := managedRunOutput(ctx, e.runs, runID, path)
	if err != nil {
		return "", "", err
	}
	dir, root = outputImageDir(view, artifact)
	return dir, root, nil
}

// errNotManagedOutput is a body_path that is not one of the run's file
// outputs.
var errNotManagedOutput = errors.New("with body_path must be an earlier step's file output, ${{ steps.<id>.outputs.<file>.path }}")

// managedRunOutput is the run and its file output at path: Legato's own
// copy of a file an earlier step produced, as a gate's body_path is. Any
// other path, an agent's (or a link in its folder), could name a file only
// the host may read, and is errNotManagedOutput. plan.publish and
// knowledge.write take a body_path through it.
func managedRunOutput(ctx context.Context, runs planPublishRuns, runID, path string) (*store.WorkflowRunView, store.WorkflowArtifact, error) {
	view, err := runs.GetWorkflowRun(ctx, runID)
	if err != nil {
		return nil, store.WorkflowArtifact{}, err
	}
	index := slices.IndexFunc(view.Artifacts, func(artifact store.WorkflowArtifact) bool { return artifact.ManagedPath == path })
	if index < 0 {
		return nil, store.WorkflowArtifact{}, fmt.Errorf("%w: %q", errNotManagedOutput, path)
	}
	return view, view.Artifacts[index], nil
}

// outputImageDir is the folder an output's file was collected from, in its
// attempt's working directory, and that working directory, which Legato
// chose and which must hold where the images' links lead (the folder
// itself is the agent's, and could be a link); the copy's folder, alone,
// when the working directory is unknown.
func outputImageDir(view *store.WorkflowRunView, artifact store.WorkflowArtifact) (dir, root string) {
	for _, attempt := range view.Attempts {
		if attempt.ID == artifact.AttemptID && attempt.WorkingDir != "" && filepath.IsLocal(artifact.OriginalPath) {
			return filepath.Join(attempt.WorkingDir, filepath.Dir(artifact.OriginalPath)), attempt.WorkingDir
		}
	}
	return filepath.Dir(artifact.ManagedPath), filepath.Dir(artifact.ManagedPath)
}

func (e *PlanPublishExecutor) Type() string { return PlanPublishStepType }

// Cancel leaves the plan: it stays on its task, whatever became of the run.
func (e *PlanPublishExecutor) Cancel(_ context.Context, attempt store.WorkflowStepAttempt) error {
	e.forget(attempt.ID)
	return nil
}

// planPublishTarget is a plan.publish step's resolved with.
type planPublishTarget struct {
	in         PlanPublishInput
	authorTask string
	authorSlot string
}

func planPublishTargetOf(with map[string]any) (planPublishTarget, error) {
	task, err := interviewTaskID(with["task"])
	if err != nil || strings.TrimSpace(task) == "" {
		return planPublishTarget{}, errors.New("with task must be the task the plan is on")
	}
	text := func(name string) string {
		value, _ := workflowString(with, name, false)
		return strings.TrimSpace(value)
	}
	target := planPublishTarget{in: PlanPublishInput{TaskID: strings.TrimSpace(task), Name: text("name"), Kind: text("kind"),
		Title: text("title"), Approval: text("approval"), Path: text("body_path")}}
	if target.in.Name == "" {
		return planPublishTarget{}, errors.New("with name must name the plan")
	}
	if target.in.Path == "" {
		return planPublishTarget{}, errors.New("with body_path must be the Markdown file to publish")
	}
	target.in.Kind = cmp.Or(target.in.Kind, store.PlanKindPlan)
	target.in.Approval = cmp.Or(target.in.Approval, store.PlanApprovalRequired)
	if target.in.Approval != store.PlanApprovalNone && target.in.Approval != store.PlanApprovalRequired {
		return planPublishTarget{}, fmt.Errorf("with approval must be none or required, not %q", target.in.Approval)
	}
	target.authorTask, target.authorSlot, err = planPublishAuthor(with["author"])
	return target, err
}

// planPublishAuthor is a step's author input: its task and slot (main when
// not given), or nothing without one.
func planPublishAuthor(author any) (task, slot string, err error) {
	if author == nil {
		return "", "", nil
	}
	fields, ok := author.(map[string]any)
	if !ok {
		return "", "", errors.New("with author must be {task: <task>, slot: <slot>}")
	}
	task, err = interviewTaskID(fields["task"])
	if err != nil || strings.TrimSpace(task) == "" {
		return "", "", errors.New("with author.task must be the task whose agent revises the plan")
	}
	named, _ := fields["slot"].(string)
	slot = cmp.Or(strings.TrimSpace(named), store.SlotMain)
	if IsNamedSlot(slot) {
		if err := ValidateAgentSlot(slot); err != nil {
			return "", "", fmt.Errorf("with author.slot: %w", err)
		}
	}
	return strings.TrimSpace(task), slot, nil
}

// planURL is a plan's page in the web UI, as a path.
func planURL(planID string) string { return "/plans/" + planID }

func (e *PlanPublishExecutor) Start(ctx context.Context, step ResolvedWorkflowStep) (WorkflowExecutionResult, error) {
	if e.plans == nil {
		return WorkflowExecutionResult{}, errors.New("plan.publish needs Legato's plans, which this Legato was not given")
	}
	target, err := planPublishTargetOf(step.With)
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	if target.in.ImageDir, target.in.ImageRoot, err = e.managedOutput(ctx, step.RunID, target.in.Path); err != nil {
		return WorkflowExecutionResult{}, err
	}
	published, err := e.plans.Publish(ctx, target.in)
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	plan := published.View.Plan
	if target.in.Approval == store.PlanApprovalNone {
		return WorkflowExecutionResult{Status: "succeeded", Outputs: map[string]any{
			"plan_id": plan.ID, "revision": plan.LatestRevision, "url": planURL(plan.ID),
		}}, nil
	}
	return WorkflowExecutionResult{Status: WorkflowStepWaiting}, nil
}

func (e *PlanPublishExecutor) forget(attemptID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.told, attemptID)
}

// tellOnce reports whether the author has yet to be told of a revision,
// and marks it told.
func (e *PlanPublishExecutor) tellOnce(attemptID string, revision int) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.told[attemptID] == revision {
		return false
	}
	e.told[attemptID] = revision
	return true
}

// changesMessage is what the author is told when the operator requests
// changes: where the comments are, what to revise, and how to publish the
// next revision under the same name.
func (e *PlanPublishExecutor) changesMessage(target planPublishTarget, plan store.Plan) string {
	command := "legato"
	if e.binaryPath != "" {
		command = shellWorkflowCommand(e.binaryPath)
	}
	return fmt.Sprintf("%sThe operator requested changes on revision %d of the plan %q (%s) on task %s. "+
		"Read their comments and answers: %s plan feedback --json --task %s --name %s\n"+
		"Revise the document you wrote (Legato published its copy, %s) to answer them, then publish your revised file as the next revision under the same name: %s plan submit <your file> --task %s --name %s\n"+
		"The workflow waits for it, and for the operator's verdict on it.",
		planPublishMessageTag, plan.LatestRevision, plan.Title, plan.ID, plan.TaskID,
		command, shellQuoteArg(plan.TaskID), shellQuoteArg(plan.Name),
		target.in.Path, command, shellQuoteArg(plan.TaskID), shellQuoteArg(plan.Name))
}

// shellQuoteArg is an argument as a POSIX shell reads it back.
func shellQuoteArg(arg string) string {
	if arg != "" && strings.IndexFunc(arg, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./:@", r))
	}) < 0 {
		return arg
	}
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}

// tellAuthor sends the author the operator's request for changes, bringing
// its agent back from its saved conversation when it is not running.
func (e *PlanPublishExecutor) tellAuthor(ctx context.Context, target planPublishTarget, plan store.Plan) error {
	if e.agents == nil {
		return errors.New("this Legato cannot message agents")
	}
	if _, err := e.agents.AgentSessionInSlot(ctx, target.authorTask, target.authorSlot); err != nil {
		if _, err := e.agents.ResumeAgentInSlot(ctx, target.authorTask, target.authorSlot); err != nil {
			return fmt.Errorf("the author, the agent in task %s's %s slot, could not be reached: %w", target.authorTask, target.authorSlot, err)
		}
	}
	return e.agents.PromptAgent(ctx, AgentSlotKey(target.authorTask, target.authorSlot), e.changesMessage(target, plan))
}

// planPublishSettlement is what becomes of a waiting plan.publish step.
type planPublishSettlement struct {
	outputs map[string]any
	failure string
}

// settle reads a waiting step's plan: approved completes it, rejected or
// withdrawn fails it, changes requested tells the author (or, with none,
// completes the step), and anything else leaves it waiting (nil).
func (e *PlanPublishExecutor) settle(ctx context.Context, attempt store.WorkflowStepAttempt, target planPublishTarget) (*planPublishSettlement, error) {
	plan, err := e.plans.Resolve(ctx, target.in.TaskID, target.in.Name)
	if errors.Is(err, store.ErrNotFound) {
		return &planPublishSettlement{failure: fmt.Sprintf("the plan %q on task %s was withdrawn", target.in.Name, target.in.TaskID)}, nil
	}
	if err != nil {
		return nil, err
	}
	outputs := func(decision string) map[string]any {
		return map[string]any{"plan_id": plan.ID, "revision": plan.LatestRevision, "url": planURL(plan.ID), "decision": decision}
	}
	switch plan.Status {
	case "approved", "completed":
		return &planPublishSettlement{outputs: outputs("approved")}, nil
	case store.PlanStatusPublished:
		// Published since, with no approval to wait for.
		return &planPublishSettlement{outputs: outputs(store.PlanStatusPublished)}, nil
	case "rejected":
		return &planPublishSettlement{failure: fmt.Sprintf("the operator rejected the plan %q (%s)", plan.Title, planURL(plan.ID))}, nil
	case "changes_requested":
		if target.authorTask == "" {
			return &planPublishSettlement{outputs: outputs("changes_requested")}, nil
		}
		if e.tellOnce(attempt.ID, plan.LatestRevision) {
			if err := e.tellAuthor(ctx, target, *plan); err != nil {
				e.forget(attempt.ID)
				return nil, err
			}
		}
	}
	return nil, nil
}

// CheckPlanPublishes settles every plan.publish step that waits on its
// plan's verdict.
func (s *WorkflowService) CheckPlanPublishes(ctx context.Context) error {
	executor, ok := s.executors[PlanPublishStepType].(*PlanPublishExecutor)
	if !ok {
		return nil
	}
	attempts, err := s.WaitingAttempts(ctx, PlanPublishStepType)
	if err != nil {
		return err
	}
	var errs []error
	for _, attempt := range attempts {
		with, err := s.attemptWith(ctx, attempt)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		target, err := planPublishTargetOf(with)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		settled, err := executor.settle(ctx, attempt, target)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", attempt.Path, err))
			continue
		}
		if settled != nil {
			errs = append(errs, s.settlePlanPublish(ctx, executor, attempt, settled))
		}
	}
	return errors.Join(errs...)
}

// settlePlanPublish completes or fails a waiting plan.publish step as its
// plan's verdict says. A step another Legato settled first is no error.
func (s *WorkflowService) settlePlanPublish(ctx context.Context, executor *PlanPublishExecutor, attempt store.WorkflowStepAttempt, settled *planPublishSettlement) error {
	var err error
	if settled.failure != "" {
		_, err = s.FailWaiting(ctx, attempt.RunID, attempt.Path, attempt.ID, settled.failure)
	} else {
		_, err = s.CompleteWaiting(ctx, attempt.RunID, attempt.Path, attempt.ID, settled.outputs)
	}
	var recorded *StepRecordedError
	if errors.Is(err, store.ErrWorkflowStateConflict) {
		return nil
	}
	if err == nil || errors.As(err, &recorded) {
		executor.forget(attempt.ID)
	}
	return err
}

// StartPlanPublishLoop settles the waiting plan.publish steps at once,
// after each change to a plan (EventPlanChanged), and every interval, for
// a verdict given in another process. It returns a function that stops it.
func (s *WorkflowService) StartPlanPublishLoop(ctx context.Context, bus *events.Bus, every time.Duration) func() {
	ctx, cancel := context.WithCancel(ctx)
	var changed <-chan events.Event
	if bus != nil {
		changed = bus.Subscribe(events.EventPlanChanged)
	}
	done := make(chan struct{})
	check := func() {
		if err := s.CheckPlanPublishes(ctx); err != nil && ctx.Err() == nil {
			log.Printf("workflows: plan verdicts: %v", err)
		}
	}
	go func() {
		defer close(done)
		check()
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				check()
			case <-changed:
				check()
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			<-done
			if bus != nil {
				bus.Unsubscribe(changed)
			}
		})
	}
}
