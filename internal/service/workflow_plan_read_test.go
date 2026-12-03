package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/storetest"
)

// planReadFixture is a task with a spec published in revisions, and a
// workflow service with plan.read (and plan.publish, which takes its file).
type planReadFixture struct {
	workflows *WorkflowService
	plans     *PlanService
}

func newPlanReadFixture(t *testing.T, revisions ...string) *planReadFixture {
	t.Helper()
	db := storetest.New(t)
	createTask(t, db, "AG-11134")
	plans := NewPlanService(db, nil, nil)
	dir := t.TempDir()
	for i, markdown := range revisions {
		path := filepath.Join(dir, fmt.Sprintf("spec-%d.md", i+1))
		if err := os.WriteFile(path, []byte(markdown), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := plans.Publish(context.Background(), PlanPublishInput{TaskID: "AG-11134", Name: "AG-11134 spec", Kind: store.PlanKindSpec, Approval: store.PlanApprovalNone, Path: path}); err != nil {
			t.Fatal(err)
		}
	}
	workflows := NewWorkflowServiceWithOutputs(db, []WorkflowExecutor{NewPlanReadExecutor(plans), NewPlanPublishExecutor(plans, db, nil, "")}, t.TempDir())
	return &planReadFixture{workflows: workflows, plans: plans}
}

// run starts a workflow of the given steps and returns it as it stands.
func (f *planReadFixture) run(t *testing.T, steps string) *store.WorkflowRunView {
	t.Helper()
	def, err := workflowengine.Parse("read.yaml", []byte("schema_version: 2\nname: read\ntitle: Read\nsteps:\n"+steps))
	if err != nil {
		t.Fatal(err)
	}
	view, err := f.workflows.Start(context.Background(), def, nil)
	if err != nil {
		t.Fatal(err)
	}
	after, err := f.workflows.Show(context.Background(), view.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	return after
}

const readSpecStep = `  - id: spec
    title: Read the spec
    type: plan.read
`

func TestPlanReadReadsTheLatestRevision(t *testing.T) {
	t.Parallel()
	f := newPlanReadFixture(t, "# Spec\n\nRound one.\n", "# Spec\n\nRound two.\n", "# Spec\n\nRound three.\n")
	view := f.run(t, readSpecStep+`    with: {task: AG-11134, name: AG-11134 spec}
`)
	if step := stepOf(t, view, "spec"); step.Status != "succeeded" {
		t.Fatalf("step = %s: %s", step.Status, step.Error)
	}
	outputs := stepOutputs(t, view, "spec")
	want := map[string]any{"markdown": "# Spec\n\nRound three.\n", "revision": float64(3), "plan_id": "pl-AG-11134-AG-11134 spec", "status": store.PlanStatusPublished, "kind": store.PlanKindSpec}
	for key, value := range want {
		if outputs[key] != value {
			t.Errorf("outputs[%s] = %#v, want %#v", key, outputs[key], value)
		}
	}
}

func TestPlanReadReadsTheRevisionItIsGiven(t *testing.T) {
	t.Parallel()
	f := newPlanReadFixture(t, "# Spec\n\nRound one.\n", "# Spec\n\nRound two.\n", "# Spec\n\nRound three.\n")
	view := f.run(t, readSpecStep+`    with: {task: AG-11134, name: AG-11134 spec, revision: 2}
`)
	outputs := stepOutputs(t, view, "spec")
	if outputs["revision"] != float64(2) || outputs["markdown"] != "# Spec\n\nRound two.\n" {
		t.Fatalf("outputs = %v", outputs)
	}
}

// The file output is the revision's Markdown, kept by the run as a managed
// file, so a later step that takes only the run's own files accepts it.
func TestPlanReadKeepsTheRevisionAsAFileOfTheRun(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newPlanReadFixture(t, "# Spec\n\nRound one.\n", "# Spec\n\nRound two.\n")
	view := f.run(t, readSpecStep+`    with: {task: AG-11134, name: AG-11134 spec, revision: 1}
  - id: again
    title: Publish it under another name
    type: plan.publish
    with: {task: AG-11134, name: copy, body_path: "${{ steps.spec.outputs.path }}", approval: none}
`)
	outputs := stepOutputs(t, view, "spec")
	path, _ := outputs["path"].(string)
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "# Spec\n\nRound one.\n" {
		t.Fatalf("file %q = %q, %v", path, data, err)
	}
	if len(view.Artifacts) != 1 || view.Artifacts[0].ManagedPath != path || view.Artifacts[0].MediaType != "text/markdown" || view.Artifacts[0].OutputKey != "path" {
		t.Fatalf("artifacts = %+v", view.Artifacts)
	}
	if step := stepOf(t, view, "again"); step.Status != "succeeded" {
		t.Fatalf("plan.publish of the file = %s: %s", step.Status, step.Error)
	}
	copied, err := f.plans.Resolve(ctx, "AG-11134", "copy")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := f.plans.PlanAt(ctx, copied.ID, 0); err != nil || got.Revision.Markdown != "# Spec\n\nRound one.\n" {
		t.Fatalf("copy = %+v, %v", got, err)
	}
}

func TestPlanReadFailsForAMissingPlan(t *testing.T) {
	t.Parallel()
	f := newPlanReadFixture(t)
	view := f.run(t, readSpecStep+`    with: {task: AG-11134, name: AG-11134 spec}
`)
	if step := stepOf(t, view, "spec"); step.Status != "failed" || step.ErrorCode != "plan_not_found" {
		t.Fatalf("step = %s %q: %s", step.Status, step.ErrorCode, step.Error)
	}
}

func TestPlanReadFailsForAMissingRevision(t *testing.T) {
	t.Parallel()
	f := newPlanReadFixture(t, "# Spec\n")
	view := f.run(t, readSpecStep+`    with: {task: AG-11134, name: AG-11134 spec, revision: 4, optional: true}
`)
	if step := stepOf(t, view, "spec"); step.Status != "failed" || step.ErrorCode != "revision_not_found" {
		t.Fatalf("step = %s %q: %s", step.Status, step.ErrorCode, step.Error)
	}
}

func TestPlanReadOfAMissingOptionalPlanSucceedsEmpty(t *testing.T) {
	t.Parallel()
	f := newPlanReadFixture(t)
	view := f.run(t, readSpecStep+`    with: {task: AG-11134, name: AG-11134 spec, optional: true}
`)
	if step := stepOf(t, view, "spec"); step.Status != "succeeded" {
		t.Fatalf("step = %s: %s", step.Status, step.Error)
	}
	outputs := stepOutputs(t, view, "spec")
	want := map[string]any{"markdown": "", "revision": float64(0), "plan_id": "", "status": "", "kind": "", "path": ""}
	for key, value := range want {
		if outputs[key] != value {
			t.Errorf("outputs[%s] = %#v, want %#v", key, outputs[key], value)
		}
	}
	if len(view.Artifacts) != 0 {
		t.Fatalf("artifacts = %+v", view.Artifacts)
	}
}
