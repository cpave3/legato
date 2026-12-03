package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// PlanReadStepType is plan.read (LEG-769; workflowengine.PlanReadStepType):
// a revision of a named plan on a task read into the run, its Markdown as
// text and as a file the run keeps.
const PlanReadStepType = "plan.read"

// The codes a plan.read step fails with.
const (
	PlanReadPlanNotFound     = "plan_not_found"
	PlanReadRevisionNotFound = "revision_not_found"
)

// planReadFileKey is the output that holds the revision as a file.
const planReadFileKey = "path"

// PlanReader is what plan.read needs of the plan service: the reads the
// API makes.
type PlanReader interface {
	Resolve(ctx context.Context, taskID, name string) (*store.Plan, error)
	PlanAt(ctx context.Context, planID string, number int) (*PlanView, error)
}

// workflowFileKeeper is an executor that keeps files it makes as the run's
// own; the workflow service gives it its collector.
type workflowFileKeeper interface {
	keepFilesWith(*WorkflowOutputCollector)
}

// PlanReadExecutor is plan.read.
type PlanReadExecutor struct {
	plans PlanReader
	files *WorkflowOutputCollector
}

// NewPlanReadExecutor makes plan.read. The workflow service it is given to
// keeps its file output.
func NewPlanReadExecutor(plans PlanReader) *PlanReadExecutor {
	return &PlanReadExecutor{plans: plans}
}

func (e *PlanReadExecutor) keepFilesWith(files *WorkflowOutputCollector) { e.files = files }

func (e *PlanReadExecutor) Type() string { return PlanReadStepType }

// Cancel has nothing to undo: the step only reads.
func (e *PlanReadExecutor) Cancel(context.Context, store.WorkflowStepAttempt) error { return nil }

// planReadTarget is a plan.read step's resolved with.
type planReadTarget struct {
	task, name string
	revision   int
	optional   bool
}

func planReadTargetOf(with map[string]any) (planReadTarget, error) {
	task, err := interviewTaskID(with["task"])
	if err != nil || strings.TrimSpace(task) == "" {
		return planReadTarget{}, errors.New("with task must be the task the plan is on")
	}
	name, _ := workflowString(with, "name", false)
	target := planReadTarget{task: strings.TrimSpace(task), name: strings.TrimSpace(name)}
	if target.name == "" {
		return planReadTarget{}, errors.New("with name must name the plan")
	}
	if target.revision, err = planReadRevision(with["revision"]); err != nil {
		return planReadTarget{}, err
	}
	if target.optional, err = workflowBool(with, "optional"); err != nil {
		return planReadTarget{}, err
	}
	return target, nil
}

// planReadRevision is with revision: 0 (the latest) when empty, else a
// revision number, which an expression may give as text.
func planReadRevision(value any) (int, error) {
	if value == nil {
		return 0, nil
	}
	if text, ok := value.(string); ok {
		if strings.TrimSpace(text) == "" {
			return 0, nil
		}
		n, err := strconv.Atoi(strings.TrimSpace(text))
		if err != nil || n < 1 {
			return 0, fmt.Errorf("with revision must be a revision number, not %q", text)
		}
		return n, nil
	}
	n, err := workflowInt(value)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("with revision must be a revision number, not %v", value)
	}
	return n, nil
}

// emptyPlanReadOutputs are an optional step's outputs when there is no plan.
func emptyPlanReadOutputs() map[string]any {
	return map[string]any{"markdown": "", "revision": 0, "plan_id": "", "status": "", "kind": "", planReadFileKey: ""}
}

func (e *PlanReadExecutor) Start(ctx context.Context, step ResolvedWorkflowStep) (WorkflowExecutionResult, error) {
	if e.plans == nil {
		return WorkflowExecutionResult{}, errors.New("plan.read needs Legato's plans, which this Legato was not given")
	}
	if e.files == nil {
		return WorkflowExecutionResult{}, errors.New("plan.read needs the run's files, which this Legato was not given")
	}
	target, err := planReadTargetOf(step.With)
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	plan, err := e.plans.Resolve(ctx, target.task, target.name)
	if errors.Is(err, store.ErrNotFound) {
		if target.optional {
			return WorkflowExecutionResult{Status: "succeeded", Outputs: emptyPlanReadOutputs()}, nil
		}
		return WorkflowExecutionResult{}, &WorkflowStepError{Code: PlanReadPlanNotFound, Err: err,
			Message: fmt.Sprintf("%s: task %s has no plan named %q", PlanReadPlanNotFound, target.task, target.name)}
	}
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	view, err := e.plans.PlanAt(ctx, plan.ID, target.revision)
	if errors.Is(err, store.ErrNotFound) {
		return WorkflowExecutionResult{}, &WorkflowStepError{Code: PlanReadRevisionNotFound, Err: err, Link: planURL(plan.ID),
			Message: fmt.Sprintf("%s: the plan %q on task %s has no revision %d; its latest is %d", PlanReadRevisionNotFound, target.name, target.task, target.revision, plan.LatestRevision)}
	}
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	revision := view.Revision
	file, err := e.files.Keep(ctx, step, planReadFileKey, fmt.Sprintf("plan-revision-%d.md", revision.Revision), "text/markdown", []byte(revision.Markdown))
	if err != nil {
		return WorkflowExecutionResult{}, fmt.Errorf("keeping revision %d as a file: %w", revision.Revision, err)
	}
	return WorkflowExecutionResult{Status: "succeeded", Outputs: map[string]any{
		"markdown": revision.Markdown, "revision": revision.Revision, "plan_id": view.Plan.ID,
		"status": view.Plan.Status, "kind": view.Plan.Kind, planReadFileKey: file.ManagedPath,
	}}, nil
}
