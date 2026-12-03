package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// newRefinePlanFixture is newRefineFixture whose refinements publish to the
// card's plans.
func newRefinePlanFixture(t *testing.T) (*refineFixture, *PlanService) {
	t.Helper()
	db := storetest.New(t)
	createTask(t, db, "card-1")
	agents := newFakeRefineAgents(t, db)
	dataDir := t.TempDir()
	plans := NewPlanService(db, nil, nil)
	steps := NewRefineSteps(agents, dataDir, "", nil)
	steps.SetPlans(plans)
	svc := NewWorkflowServiceWithOutputs(db, steps.Executors(), t.TempDir())
	// Its findings gate is the plan's decision (LEG-780).
	svc.SetGateSubjects(plans, nil)
	return &refineFixture{t: t, db: db, svc: svc, agents: agents, dataDir: dataDir}, plans
}

func TestARefinementPublishesEachRoundAsARevisionWithTheFindingsOnIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, plans := newRefinePlanFixture(t)
	spec := f.authorWrote("# AG-123 spec\n\nStore the rows.\n")
	f.start(map[string]string{"task": "card-1", "artifact": spec, "author": "author-1", "plan_name": "AG-123 spec"})
	planID := "pl-card-1-AG-123 spec"

	// Round 1: one blocking finding about words in the text, one minor
	// about words it does not hold.
	if err := f.critique(`[{"id":"f1","severity":"blocking","title":"Which store?","detail":"Name it.","quote":"Store the rows."},
		{"id":"f2","severity":"minor","title":"Who reads them?","quote":"readers"}]`); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(spec, []byte("# AG-123 spec\n\nStore the rows in SQLite.\n\nNo replication.\n"), 0o600)
	if err := f.answer(`[{"finding":"f1","how":"edited","quote":"Store the rows in SQLite."}]`); err != nil {
		t.Fatal(err)
	}
	// Round 2: the author rules one out of scope in the text.
	if err := f.critique(`[{"id":"g1","severity":"blocking","title":"What of replication?","quote":"No replication."}]`); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(spec, []byte("# AG-123 spec\n\nStore the rows in SQLite.\n\nNo replication: out of scope, a later ticket.\n"), 0o600)
	if err := f.answer(`[{"finding":"g1","how":"out_of_scope","quote":"out of scope, a later ticket"}]`); err != nil {
		t.Fatal(err)
	}
	// Round 3: clean.
	if err := f.critique(`[{"id":"h1","severity":"minor","title":"Say which SQLite version"}]`); err != nil {
		t.Fatal(err)
	}

	out := f.outputs()
	if out["outcome"] != "clean" || out["plan_id"] != planID {
		t.Fatalf("outputs = %v", out)
	}
	plan, err := plans.Resolve(ctx, "card-1", "AG-123 spec")
	if err != nil {
		t.Fatal(err)
	}
	if plan.LatestRevision != 3 || plan.Kind != store.PlanKindSpec || plan.Status != store.PlanStatusPublished || plan.Title != "AG-123 spec" {
		t.Fatalf("plan = %+v, want 3 revisions of a published spec", plan)
	}
	if queue, _ := plans.Queue(ctx); len(queue) != 0 {
		t.Fatalf("queue = %+v", queue)
	}
	revisions, err := plans.Revisions(ctx, planID)
	if err != nil || len(revisions) != 3 {
		t.Fatalf("revisions = %+v, %v", revisions, err)
	}
	revisionOf := map[string]int{}
	for _, revision := range revisions {
		revisionOf[revision.ID] = revision.Revision
	}
	view, err := plans.Plan(ctx, planID)
	if err != nil {
		t.Fatal(err)
	}
	type want struct {
		revision   int
		anchored   bool
		resolution string
		quote      string
	}
	wants := map[string]want{
		"f1": {1, true, "edited", "Store the rows in SQLite."},
		"f2": {1, false, PlanFindingOpen, ""},
		"g1": {2, true, "out_of_scope", "out of scope, a later ticket"},
		"h1": {3, false, PlanFindingOpen, ""},
	}
	if len(view.Comments) != len(wants) {
		t.Fatalf("comments = %+v", view.Comments)
	}
	for _, comment := range view.Comments {
		w, ok := wants[comment.FindingID]
		if !ok || comment.AuthorKind != store.PlanCommentCritic {
			t.Fatalf("comment = %+v", comment)
		}
		if got := revisionOf[comment.RevisionID]; got != w.revision {
			t.Errorf("%s is on revision %d, want %d", comment.FindingID, got, w.revision)
		}
		if (comment.SelectionStart != nil) != w.anchored || comment.Resolution != w.resolution || comment.ResolutionQuote != w.quote {
			t.Errorf("%s = %+v, want %+v", comment.FindingID, comment, w)
		}
		if comment.Round == 0 || comment.Severity == "" {
			t.Errorf("%s lacks its round or severity: %+v", comment.FindingID, comment)
		}
	}
}

func TestANewAuthorsDraftIsTheFirstRevision(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, plans := newRefinePlanFixture(t)
	f.start(map[string]string{"task": "card-1", "author": "new", "brief": "Write a spec", "max_rounds": "1"})
	if _, err := plans.Resolve(ctx, "card-1", "artifact"); err == nil {
		t.Fatal("a plan was published before the draft")
	}
	draft := f.waiting("draft")
	_ = os.WriteFile(filepath.Join(f.agents.spawns[0].opts.WorkingDir, "artifact.md"), []byte("# Row store\n"), 0o600)
	if _, err := f.svc.Complete(ctx, f.runID, draft.Path, draft.ID, nil, nil); err != nil {
		t.Fatal(err)
	}
	plan, err := plans.Resolve(ctx, "card-1", "artifact")
	if err != nil || plan.LatestRevision != 1 || plan.Title != "Row store" {
		t.Fatalf("plan = %+v, %v", plan, err)
	}
	// At max_rounds the gate's body links to the plan.
	if err := f.critique(refineTwoFindings); err != nil {
		t.Fatal(err)
	}
	gate := f.view()
	if gate.Run.CurrentStepID != "decide" {
		t.Fatalf("run = %+v", gate.Run)
	}
	open, err := os.ReadFile(filepath.Join(f.dataDir, RefineFolder, f.waitingRefineID(), "open.md"))
	if err != nil || !strings.Contains(string(open), "(/plans/"+plan.ID+")") {
		t.Fatalf("open.md = %q, %v", open, err)
	}
}

// waitingRefineID is the run's refinement, the open step's refine_id.
func (f *refineFixture) waitingRefineID() string {
	f.t.Helper()
	outputs := stepOutputs(f.t, f.view(), "open")
	id, _ := outputs["refine_id"].(string)
	if id == "" {
		f.t.Fatalf("open's outputs = %v", outputs)
	}
	return id
}

func TestARefinementWithPublishPlanOffPublishesNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, plans := newRefinePlanFixture(t)
	spec := f.authorWrote("# Spec\n")
	f.start(map[string]string{"task": "card-1", "artifact": spec, "author": "author-1", "publish_plan": "false"})
	if err := f.critique(`[{"id":"m1","severity":"minor","title":"Wording"}]`); err != nil {
		t.Fatal(err)
	}
	if items, err := plans.TaskPlans(ctx, "card-1"); err != nil || len(items) != 0 {
		t.Fatalf("plans = %+v, %v", items, err)
	}
	if out := f.outputs(); out["outcome"] != "clean" || out["plan_id"] != "" {
		t.Fatalf("outputs = %v", out)
	}
}
