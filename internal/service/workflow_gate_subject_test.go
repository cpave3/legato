package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// A gate that names its design or plan is that subject's decision, not a
// second one (LEG-780). These tests are the LEG-778 scenario: a design
// proposal run whose gate waited on after the design was approved on its
// canvas.

type boundGateFixture struct {
	store     *store.Store
	workflows *WorkflowService
	designs   *DesignService
	plans     *PlanService
	messages  *designMessages
	revise    *funcExecutor
}

func newBoundGateFixture(t *testing.T, bus *events.Bus) *boundGateFixture {
	t.Helper()
	f := &boundGateFixture{store: newReviewTestStore(t), messages: &designMessages{}}
	createTask(t, f.store, "task-1")
	f.designs = NewDesignService(f.store, NewDesignFileStore(filepath.Join(t.TempDir(), "design-files")), bus)
	f.designs.SetMessenger(f.messages)
	f.plans = NewPlanService(f.store, nil, bus)
	// The revise step stands for the agent that revises: it submits the
	// design's next revision.
	f.revise = &funcExecutor{typeName: "task.note", run: func(ResolvedWorkflowStep, int) (WorkflowExecutionResult, error) {
		if _, err := f.designs.Submit(context.Background(), DesignSubmitInput{TaskID: "task-1", Name: "sidebar", BundleDir: sidebarBundle(t)}); err != nil {
			return WorkflowExecutionResult{}, err
		}
		return succeeded(map[string]any{})
	}}
	f.workflows = NewWorkflowService(f.store, []WorkflowExecutor{f.revise})
	f.workflows.SetGateSubjects(f.plans, f.designs)
	return f
}

func (f *boundGateFixture) submitDesign(t *testing.T) string {
	t.Helper()
	view, err := f.designs.Submit(context.Background(), DesignSubmitInput{TaskID: "task-1", Name: "sidebar", BundleDir: sidebarBundle(t), AuthorTaskID: "task-1"})
	if err != nil {
		t.Fatal(err)
	}
	return view.Design.ID
}

func (f *boundGateFixture) designStatus(t *testing.T, id string) string {
	t.Helper()
	design, err := f.store.GetDesign(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return design.Status
}

func (f *boundGateFixture) run(t *testing.T, text string, inputs map[string]string) *store.WorkflowRunView {
	t.Helper()
	view, err := f.workflows.Start(context.Background(), loopDefinition(t, text), inputs)
	if err != nil {
		t.Fatal(err)
	}
	return view
}

func (f *boundGateFixture) show(t *testing.T, runID string) *store.WorkflowRunView {
	t.Helper()
	view, err := f.workflows.Show(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	return view
}

// The design proposal: a gate on the design in a loop whose Revise pass
// runs the revise step.
const designProposal = `schema_version: 2
name: design-proposal
title: Design proposal
inputs:
  design: {type: string}
steps:
  - id: rounds
    loop: {repeat: true, max: 5, until: {field: loop.last.choice, in: [Approve]}}
    outputs:
      choice: {type: string, value: "${{ steps.ask.outputs.choice }}"}
    steps:
      - id: ask
        type: gate
        with: {title: "Approve the design?", design: "${{ workflow.inputs.design }}", options: [Approve, Revise, Stop]}
      - id: revise
        if: {field: steps.ask.outputs.choice, equals: Revise}
        type: task.note
        with: {task: "${{ workflow.task }}", note: revise}
`

// Approving on the canvas resolves the gate, even though nothing listened
// when the verdict was given: the check reads it back from the store.
func TestApprovingABoundDesignOnItsCanvasResolvesTheGate(t *testing.T) {
	t.Parallel()
	f := newBoundGateFixture(t, nil)
	ctx := context.Background()
	design := f.submitDesign(t)
	view := f.run(t, designProposal, map[string]string{"design": design})
	if got := stepOf(t, view, "rounds/0/ask").Status; got != WorkflowStepWaiting {
		t.Fatalf("the gate = %s, want waiting", got)
	}

	if err := f.designs.Approve(ctx, design); err != nil {
		t.Fatal(err)
	}
	if err := f.workflows.CheckBoundGates(ctx); err != nil {
		t.Fatal(err)
	}
	view = f.show(t, view.Run.ID)
	if view.Run.Status != "succeeded" {
		t.Fatalf("run = %s at %s, want succeeded", view.Run.Status, view.Run.CurrentStepID)
	}
	if got := outputsOf(t, stepOf(t, view, "rounds/0/ask"))["choice"]; got != "Approve" {
		t.Fatalf("the gate's choice = %v, want Approve", got)
	}
	if len(f.revise.starts) != 0 {
		t.Fatalf("the revise step ran %d times", len(f.revise.starts))
	}
}

// Request changes on the canvas is the gate's Revise: the loop's revise
// step revises (the author is not told by the design as well), and the
// gate opens again on the new revision, whose details it shows. A choice
// on the gate then records the verdict on the design.
func TestRequestingChangesOnABoundDesignRevisesThroughTheLoop(t *testing.T) {
	t.Parallel()
	f := newBoundGateFixture(t, nil)
	ctx := context.Background()
	design := f.submitDesign(t)
	view := f.run(t, designProposal, map[string]string{"design": design})

	if err := f.designs.RequestChanges(ctx, design); err != nil {
		t.Fatal(err)
	}
	for _, message := range f.messages.sent {
		if strings.Contains(message, "Changes requested") {
			t.Fatalf("the author was told by the design as well as the loop: %q", message)
		}
	}
	if err := f.workflows.CheckBoundGates(ctx); err != nil {
		t.Fatal(err)
	}
	view = f.show(t, view.Run.ID)
	if got := outputsOf(t, stepOf(t, view, "rounds/0/ask"))["choice"]; got != "Revise" {
		t.Fatalf("the gate's choice = %v, want Revise", got)
	}
	if len(f.revise.starts) != 1 {
		t.Fatalf("the revise step ran %d times, want once", len(f.revise.starts))
	}
	if got := stepOf(t, view, "rounds/1/ask").Status; got != WorkflowStepWaiting {
		t.Fatalf("the gate's next pass = %s, want waiting", got)
	}
	gate, ok := view.Details["rounds/1/ask"].(GateDetails)
	if !ok || gate.Subject == nil {
		t.Fatalf("details = %#v, want the gate's subject", view.Details["rounds/1/ask"])
	}
	if s := gate.Subject; s.Kind != "design" || s.ID != design || s.Revision != 2 || s.Status != DesignProposed || s.URL != "/designs/"+design {
		t.Fatalf("the subject = %+v, want the design at revision 2, proposed", s)
	}

	if _, err := f.workflows.StepAction(ctx, view.Run.ID, "rounds/1/ask", GateChoiceAction("Approve"), ""); err != nil {
		t.Fatal(err)
	}
	if got := f.designStatus(t, design); got != DesignApproved {
		t.Fatalf("the design = %s, want approved", got)
	}
	if view = f.show(t, view.Run.ID); view.Run.Status != "succeeded" {
		t.Fatalf("run = %s, want succeeded", view.Run.Status)
	}
}

// Stop on the gate rejects the design.
func TestStoppingABoundGateRejectsItsDesign(t *testing.T) {
	t.Parallel()
	f := newBoundGateFixture(t, nil)
	ctx := context.Background()
	design := f.submitDesign(t)
	view := f.run(t, designProposal, map[string]string{"design": design})
	view, err := f.workflows.StepAction(ctx, view.Run.ID, "rounds/0/ask", GateChoiceAction("Stop"), "")
	if err != nil {
		t.Fatal(err)
	}
	if view.Run.Status != "stopped" {
		t.Fatalf("run = %s, want stopped", view.Run.Status)
	}
	if got := f.designStatus(t, design); got != DesignRejected {
		t.Fatalf("the design = %s, want rejected", got)
	}
}

// A design withdrawn under its gate fails the gate's step.
func TestWithdrawingABoundDesignFailsItsGate(t *testing.T) {
	t.Parallel()
	f := newBoundGateFixture(t, nil)
	ctx := context.Background()
	design := f.submitDesign(t)
	view := f.run(t, designProposal, map[string]string{"design": design})
	if err := f.designs.Withdraw(ctx, design); err != nil {
		t.Fatal(err)
	}
	if err := f.workflows.CheckBoundGates(ctx); err != nil {
		t.Fatal(err)
	}
	view = f.show(t, view.Run.ID)
	// The loop's on_failure holds the failure for the operator.
	if step := stepOf(t, view, "rounds/0/ask"); step.Status != WorkflowStepPaused || !strings.Contains(step.Error, "withdrawn") {
		t.Fatalf("the gate = %s (%s), want failed (paused) for the withdrawn design", step.Status, step.Error)
	}
}

// The loop wakes on the design's event, without waiting for its interval.
func TestTheBoundGateLoopWakesOnTheVerdict(t *testing.T) {
	t.Parallel()
	bus := events.New()
	f := newBoundGateFixture(t, bus)
	ctx := context.Background()
	design := f.submitDesign(t)
	view := f.run(t, designProposal, map[string]string{"design": design})
	stop := f.workflows.StartBoundGateLoop(ctx, bus, time.Hour)
	defer stop()
	if err := f.designs.Approve(ctx, design); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for f.show(t, view.Run.ID).Run.Status != "succeeded" {
		if time.Now().After(deadline) {
			t.Fatal("the gate was not resolved after the design's approval")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (f *boundGateFixture) publishPlan(t *testing.T) string { return f.mustNewPlan(t, "search spec") }

func (f *boundGateFixture) planStatus(t *testing.T, id string) string {
	t.Helper()
	plan, err := f.store.GetPlan(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return plan.Status
}

const specGate = `schema_version: 2
name: spec
title: Spec
inputs:
  plan: {type: string}
steps:
  - id: ask
    type: gate
    with: {title: "Build it?", plan: "${{ workflow.inputs.plan }}", options: [Build it, Stop], verdicts: {approve: Build it}}
`

// The same holds for a plan: the gate puts a published plan up for a
// verdict, a verdict on the plan's page resolves the gate, and a choice on
// the gate records the verdict on the plan. With no revise option, Request
// changes on the plan is refused: nothing would revise it.
func TestABoundPlanIsDecidedFromEitherSide(t *testing.T) {
	t.Parallel()
	f := newBoundGateFixture(t, nil)
	ctx := context.Background()

	plan := f.publishPlan(t)
	view := f.run(t, specGate, map[string]string{"plan": plan})
	if got := f.planStatus(t, plan); got != "proposed" {
		t.Fatalf("the plan = %s, want proposed while its gate waits", got)
	}
	if err := f.plans.RequestChanges(ctx, plan); err == nil || !strings.Contains(err.Error(), "Build it?") {
		t.Fatalf("Request changes = %v, want it refused naming the gate", err)
	}
	if err := f.plans.Approve(ctx, plan); err != nil {
		t.Fatal(err)
	}
	if err := f.workflows.CheckBoundGates(ctx); err != nil {
		t.Fatal(err)
	}
	if got := outputsOf(t, stepOf(t, f.show(t, view.Run.ID), "ask"))["choice"]; got != "Build it" {
		t.Fatalf("the gate's choice = %v, want Build it", got)
	}

	spec2 := f.mustNewPlan(t, "other spec")
	view = f.run(t, specGate, map[string]string{"plan": spec2})
	if _, err := f.workflows.StepAction(ctx, view.Run.ID, "ask", GateChoiceAction("Build it"), ""); err != nil {
		t.Fatal(err)
	}
	if got := f.planStatus(t, spec2); got != "approved" {
		t.Fatalf("the plan = %s, want approved by the gate's choice", got)
	}
}

func (f *boundGateFixture) mustNewPlan(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "spec.md")
	if err := os.WriteFile(path, []byte("# "+name+"\n\nText.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	published, err := f.plans.Publish(context.Background(), PlanPublishInput{TaskID: "task-1", Name: name, Kind: store.PlanKindSpec, Approval: store.PlanApprovalNone, Path: path})
	if err != nil {
		t.Fatal(err)
	}
	return published.View.Plan.ID
}

// A gate whose options cannot carry its subject's verdicts is refused when
// it starts, whatever its options resolved to.
func TestABoundGateWhoseOptionsAreNotVerdictsIsRefused(t *testing.T) {
	t.Parallel()
	f := newBoundGateFixture(t, nil)
	design := f.submitDesign(t)
	view := f.run(t, `schema_version: 2
name: refused
title: Refused
inputs:
  design: {type: string}
  options: {type: json}
steps:
  - {id: ask, type: gate, with: {title: Choose, design: "${{ workflow.inputs.design }}", options: "${{ workflow.inputs.options }}"}}
`, map[string]string{"design": design, "options": `["Approve", "Later", "Stop"]`})
	if step := stepOf(t, view, "ask"); step.Status != "failed" || !strings.Contains(step.Error, `"Later"`) {
		t.Fatalf("the gate = %s (%s), want refused", step.Status, step.Error)
	}
}

// A gate that opened before it was bound (a run that reached a plan: gate
// before LEG-780) never put its plan up for a verdict: a choice on it
// still records the verdict, and so does the check once the plan is
// decided.
func TestAGateThatOpenedBeforeItWasBoundStillDecidesItsPlan(t *testing.T) {
	t.Parallel()
	f := newBoundGateFixture(t, nil)
	ctx := context.Background()
	plan := f.publishPlan(t)
	view := f.run(t, `schema_version: 2
name: old
title: Old
inputs:
  plan: {type: string}
steps:
  - {id: ask, type: gate, with: {title: "Build it?", plan: "${{ workflow.inputs.plan }}"}}
`, map[string]string{"plan": plan})
	if err := f.store.UpdatePlanStatus(ctx, plan, store.PlanStatusPublished); err != nil {
		t.Fatal(err)
	}
	if _, err := f.workflows.StepAction(ctx, view.Run.ID, "ask", GateChoiceAction("Approve"), ""); err != nil {
		t.Fatal(err)
	}
	if got := f.planStatus(t, plan); got != "approved" {
		t.Fatalf("the plan = %s, want approved", got)
	}
}
