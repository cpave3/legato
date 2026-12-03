package service

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// publishSpec publishes a spec on the task and returns its ID.
func publishSpec(t *testing.T, plans *PlanService, taskID, name string) string {
	t.Helper()
	path := writePlanFile(t, t.TempDir(), "spec.md", "# "+name+"\n\nText.\n")
	published, err := plans.Publish(context.Background(), PlanPublishInput{TaskID: taskID, Name: name, Kind: store.PlanKindSpec, Approval: store.PlanApprovalNone, Path: path})
	if err != nil {
		t.Fatal(err)
	}
	return published.View.Plan.ID
}

// The Plans page lists every plan: those waiting for the operator first (a
// proposed plan, and a published one a waiting gate names or links), then
// those changed in the last 7 days, then the rest.
func TestPlanListGroupsWaitingRecentAndOlder(t *testing.T) {
	t.Parallel()
	workflows, s := controlService(t)
	ctx := context.Background()
	createTask(t, s, "task-1")
	plans := NewPlanService(s, nil, nil)
	workflows.SetGateSubjects(plans, nil)

	bundle := t.TempDir()
	writePlanFile(t, bundle, "plan.md", "# Add search\n\nBody.\n")
	proposed, err := plans.Submit(ctx, "task-1", "search", bundle)
	if err != nil {
		t.Fatal(err)
	}
	named := publishSpec(t, plans, "task-1", "Named spec")
	linked := publishSpec(t, plans, "task-1", "Linked spec")
	ungated := publishSpec(t, plans, "task-1", "Ungated spec")
	old := publishSpec(t, plans, "task-1", "Old spec")
	if _, err := s.DB().ExecContext(ctx, `UPDATE plans SET updated_at = datetime('now', '-10 days') WHERE id = ?`, old); err != nil {
		t.Fatal(err)
	}

	gated, err := workflows.Start(ctx, parseControlWorkflow(t, fmt.Sprintf(`schema_version: 2
name: spec-gate
title: Spec gate
steps:
  - {id: approve, type: gate, with: {title: "Approve the spec to build it?", plan: %q, options: [Build it, Stop], verdicts: {approve: Build it}}}
`, named)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workflows.Start(ctx, parseControlWorkflow(t, fmt.Sprintf(`schema_version: 2
name: spec-link
title: Spec link
steps:
  - {id: approve, type: gate, with: {title: Read the spec, body: "Read [it](/plans/%s) first."}}
`, url.PathEscape(linked))), nil); err != nil {
		t.Fatal(err)
	}
	// A gate already chosen holds nothing.
	done, err := workflows.Start(ctx, parseControlWorkflow(t, fmt.Sprintf(`schema_version: 2
name: spec-done
title: Spec done
steps:
  - {id: approve, type: gate, with: {title: "Approve?", plan: %q}}
`, ungated)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workflows.StepAction(ctx, done.Run.ID, "approve", GateChoiceAction("Approve"), ""); err != nil {
		t.Fatal(err)
	}

	items, err := plans.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	groups := map[string]string{}
	var order []string
	for _, item := range items {
		groups[item.PlanID] = item.Group
		order = append(order, item.Group)
	}
	want := map[string]string{proposed.Plan.ID: PlanGroupWaiting, named: PlanGroupWaiting, linked: PlanGroupWaiting, ungated: PlanGroupRecent, old: PlanGroupOlder}
	for id, group := range want {
		if groups[id] != group {
			t.Errorf("%s in %q, want %q", id, groups[id], group)
		}
	}
	if got := strings.Join(order, ","); got != "waiting,waiting,waiting,recent,older" {
		t.Errorf("order = %s", got)
	}

	var gate *PlanGate
	for _, item := range items {
		if item.PlanID == named {
			gate = item.Gate
		}
		if item.PlanID == proposed.Plan.ID && item.Gate != nil {
			t.Errorf("proposed plan has a gate: %+v", item.Gate)
		}
	}
	if gate == nil || gate.RunID != gated.Run.ID || gate.Step != "approve" || gate.Title != "Approve the spec to build it?" ||
		strings.Join(gate.Options, ",") != "Build it,Stop" || gate.RunTitle != "Spec gate" {
		t.Fatalf("gate = %+v", gate)
	}
}

// A gate's plan is in its details, for the run page's link to it.
func TestAGateShowsThePlanItNames(t *testing.T) {
	t.Parallel()
	workflows, s := controlService(t)
	ctx := context.Background()
	createTask(t, s, "task-1")
	plans := NewPlanService(s, nil, nil)
	workflows.SetGateSubjects(plans, nil)
	spec := publishSpec(t, plans, "task-1", "Spec")
	view, err := workflows.Start(ctx, parseControlWorkflow(t, fmt.Sprintf(`schema_version: 2
name: spec-gate
title: Spec gate
steps:
  - {id: approve, type: gate, with: {title: "Approve?", plan: %q}}
`, spec)), nil)
	if err != nil {
		t.Fatal(err)
	}
	shown, err := workflows.Show(ctx, view.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gate, ok := shown.Details["approve"].(GateDetails); !ok || gate.Plan != spec || gate.Subject == nil || gate.Subject.Title != "Spec" {
		t.Fatalf("gate details = %#v", shown.Details["approve"])
	}
}

// A gate's link names the whole plan ID, as plan.publish's url writes it,
// even when the ID holds parentheses and another plan's ID is its prefix.
func TestAGateLinkNamesTheWholePlanID(t *testing.T) {
	t.Parallel()
	workflows, s := controlService(t)
	ctx := context.Background()
	createTask(t, s, "task-1")
	plans := NewPlanService(s, nil, nil)
	prefix := publishSpec(t, plans, "task-1", "Linked-spec")
	whole := publishSpec(t, plans, "task-1", "Linked-spec(v2)")
	if _, err := workflows.Start(ctx, parseControlWorkflow(t, fmt.Sprintf(`schema_version: 2
name: spec-link
title: Spec link
steps:
  - {id: approve, type: gate, with: {title: Read the spec, body: "Read [the plan](%s) first."}}
`, planURL(whole))), nil); err != nil {
		t.Fatal(err)
	}
	items, err := plans.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		want := PlanGroupRecent
		if item.PlanID == whole {
			want = PlanGroupWaiting
		}
		if item.PlanID != prefix && item.PlanID != whole {
			continue
		}
		if item.Group != want || (item.Gate != nil) != (want == PlanGroupWaiting) {
			t.Errorf("%s: group %q, gate %+v; want %q", item.PlanID, item.Group, item.Gate, want)
		}
	}
}
