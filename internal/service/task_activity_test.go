package service

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

func TestTaskActivityReturnsRelatedReviewsPlansAndWorkflowArtifacts(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	now := time.Now().UTC().Format(time.RFC3339)
	if err := db.CreateTask(ctx, store.Task{ID: "task-1", Title: "Task", Status: "Backlog", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.EnsureReviewTour(ctx, "task-1", "implementation"); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertPlanRevision(ctx, store.Plan{ID: "pl-1", TaskID: "task-1", Name: "implementation", Title: "Plan", Status: "approved", LatestRevision: 1}, store.PlanRevision{ID: "pr-1", PlanID: "pl-1", Revision: 1, Markdown: "# Plan"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateTask(ctx, store.Task{ID: "workflow-task", Title: "Workflow", Status: "Done", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	run := store.WorkflowRun{ID: "wr-1", WorkflowName: "triage", WorkflowTitle: "Triage", DefinitionSource: "test", DefinitionDigest: "sha", DefinitionJSON: "{}", InputsJSON: "{}", Status: "succeeded", TaskID: "workflow-task", RelatedTaskID: "task-1"}
	if err := db.CreateWorkflowRun(ctx, run, []store.WorkflowStep{{RunID: "wr-1", StepID: "triage", Title: "Triage", ExecutorType: "agent.run", DefinitionJSON: "{}", Status: "pending"}}); err != nil {
		t.Fatal(err)
	}
	if err := db.StartWorkflowStepAttempt(ctx, store.WorkflowStepAttempt{ID: "wa-1", RunID: "wr-1", StepID: "triage", AttemptNumber: 1, ExecutorType: "agent.run", TaskID: "workflow-task", Status: "running"}, "{}"); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertWorkflowArtifact(ctx, store.WorkflowArtifact{ID: "wfa-1", RunID: "wr-1", StepID: "triage", AttemptID: "wa-1", TaskID: "workflow-task", OutputKey: "report", ManagedPath: "/tmp/report.md", OriginalPath: "report.md", MediaType: "text/markdown", Digest: "sha"}); err != nil {
		t.Fatal(err)
	}
	activity, err := NewBoardService(db, nil).(TaskActivityService).TaskActivity(ctx, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(activity.Reviews) != 1 || activity.Reviews[0].ID != "rt-task-1-implementation" {
		t.Fatalf("reviews=%#v", activity.Reviews)
	}
	if len(activity.Plans) != 1 || activity.Plans[0].ID != "pl-1" {
		t.Fatalf("plans=%#v", activity.Plans)
	}
	if len(activity.WorkflowRuns) != 1 || len(activity.WorkflowRuns[0].Artifacts) != 1 || activity.WorkflowRuns[0].Artifacts[0].ID != "wfa-1" {
		t.Fatalf("workflows=%#v", activity.WorkflowRuns)
	}
}

func TestTaskActivityListsDelegationsWithTheirReplies(t *testing.T) {
	t.Parallel()
	db := newIntegrationStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	_ = db.CreateTask(ctx, store.Task{ID: "t1", Title: "Task", Status: "Doing", CreatedAt: now.Format(time.RFC3339), UpdatedAt: now.Format(time.RFC3339)})
	_ = db.InsertDelegation(ctx, store.Delegation{ID: "dl-1", Integration: "argus", IdempotencyKey: "k", RequestHash: "h", CaseID: "ci:a/b#1", Mode: "find_out", Target: "{}", Brief: "look", TaskID: "t1", Route: "start", State: store.DelegationPending})
	_ = db.SetDelegationDelivered(ctx, "dl-1", "start", "ex-1", true)
	_ = db.InsertCaseReply(ctx, store.CaseReply{ID: "cr-1", DelegationID: "dl-1", CaseID: "ci:a/b#1", TaskID: "t1", Body: `{"delegationId":"dl-1","outcome":"finding","text":"flaky"}`, CreatedAt: now, NextAttemptAt: now})
	_ = db.MarkCaseReplySent(ctx, "cr-1", now)

	activity, err := NewBoardService(db, nil).(TaskActivityService).TaskActivity(ctx, "t1")
	if err != nil {
		t.Fatal(err)
	}
	if len(activity.Delegations) != 1 {
		t.Fatalf("delegations = %+v", activity.Delegations)
	}
	d := activity.Delegations[0]
	if d.ID != "dl-1" || d.CaseID != "ci:a/b#1" || d.Mode != "find_out" || d.State != "delivered" || !d.Enforced || d.Brief != "look" {
		t.Fatalf("delegation = %+v", d)
	}
	if len(d.Replies) != 1 || d.Replies[0].Outcome != "finding" || d.Replies[0].Text != "flaky" || d.Replies[0].State != "sent" {
		t.Fatalf("replies = %+v", d.Replies)
	}
}

// activityRunIDs is the IDs of the workflow runs a task's activity lists, in
// its order.
func activityRunIDs(t *testing.T, db *store.Store, taskID string) []string {
	t.Helper()
	activity, err := NewBoardService(db, nil).(TaskActivityService).TaskActivity(context.Background(), taskID)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, len(activity.WorkflowRuns))
	for _, run := range activity.WorkflowRuns {
		ids = append(ids, run.Run.ID)
	}
	return ids
}

func newActivityStore(t *testing.T, tasks ...string) *store.Store {
	t.Helper()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	now := time.Now().UTC().Format(time.RFC3339)
	for _, id := range tasks {
		if err := db.CreateTask(context.Background(), store.Task{ID: id, Title: id, Status: "Backlog", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func activityRun(id, taskID, relatedTaskID string) store.WorkflowRun {
	return store.WorkflowRun{ID: id, WorkflowName: "flow", WorkflowTitle: "Flow " + id, DefinitionSource: "test", DefinitionDigest: "sha", DefinitionJSON: "{}", InputsJSON: "{}", Status: "running", TaskID: taskID, RelatedTaskID: relatedTaskID}
}

func activitySteps(runID string) []store.WorkflowStep {
	return []store.WorkflowStep{{RunID: runID, StepID: "work", Title: "Work", ExecutorType: "agent.run", DefinitionJSON: "{}", Status: "pending"}}
}

// A run that makes its card inside the run (ticket.import) and runs an agent
// on it (agent.run on: ${{ steps.card.outputs.task }}) has no related task;
// the card's activity lists it through the step's attempt.
func TestTaskActivityListsARunWhoseStepRanAnAgentOnTheTask(t *testing.T) {
	t.Parallel()
	db := newActivityStore(t, "run-task", "card")
	ctx := context.Background()
	if err := db.CreateWorkflowRun(ctx, activityRun("wr-1", "run-task", ""), activitySteps("wr-1")); err != nil {
		t.Fatal(err)
	}
	if err := db.StartWorkflowStepAttempt(ctx, store.WorkflowStepAttempt{ID: "wa-1", RunID: "wr-1", Path: "work", StepID: "work", AttemptNumber: 1, ExecutorType: "agent.run", TaskID: "run-task", Status: "running"}, "{}"); err != nil {
		t.Fatal(err)
	}
	if err := db.MarkWorkflowStepWaiting(ctx, "wr-1", "work", "wa-1", nil, "", "card"); err != nil {
		t.Fatal(err)
	}
	if got := activityRunIDs(t, db, "card"); len(got) != 1 || got[0] != "wr-1" {
		t.Fatalf("runs of card = %v, want [wr-1]", got)
	}
}

// A step's agent on the run's own task sees the run it works for.
func TestTaskActivityListsTheRunWhoseOwnTaskItIs(t *testing.T) {
	t.Parallel()
	db := newActivityStore(t, "run-task")
	if err := db.CreateWorkflowRun(context.Background(), activityRun("wr-1", "run-task", ""), activitySteps("wr-1")); err != nil {
		t.Fatal(err)
	}
	if got := activityRunIDs(t, db, "run-task"); len(got) != 1 || got[0] != "wr-1" {
		t.Fatalf("runs of run-task = %v, want [wr-1]", got)
	}
}

// A child run started by workflow.run brings its parent along, and the
// parent's parent: the Slack fix run above a one-off above its review loop.
func TestTaskActivityListsAChildRunsParents(t *testing.T) {
	t.Parallel()
	db := newActivityStore(t, "slack-task", "oneoff-task", "review-task", "card", "other")
	ctx := context.Background()
	if err := db.CreateWorkflowRun(ctx, activityRun("wr-slack", "slack-task", ""), activitySteps("wr-slack")); err != nil {
		t.Fatal(err)
	}
	oneOff := activityRun("wr-oneoff", "oneoff-task", "card")
	oneOff.ParentRunID, oneOff.ParentStepPath, oneOff.ParentAttempt = "wr-slack", "work", 1
	if _, _, err := db.CreateChildWorkflowRun(ctx, oneOff, activitySteps("wr-oneoff")); err != nil {
		t.Fatal(err)
	}
	review := activityRun("wr-review", "review-task", "card")
	review.ParentRunID, review.ParentStepPath, review.ParentAttempt = "wr-oneoff", "work", 1
	if _, _, err := db.CreateChildWorkflowRun(ctx, review, activitySteps("wr-review")); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateWorkflowRun(ctx, activityRun("wr-other", "other", "other"), activitySteps("wr-other")); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, id := range activityRunIDs(t, db, "card") {
		if got[id] {
			t.Fatalf("run %s listed twice", id)
		}
		got[id] = true
	}
	if len(got) != 3 || !got["wr-slack"] || !got["wr-oneoff"] || !got["wr-review"] {
		t.Fatalf("runs of card = %v, want wr-slack, wr-oneoff and wr-review", got)
	}
}

func TestTaskActivityListsTheTasksDesigns(t *testing.T) {
	t.Parallel()
	db := newIntegrationStore(t)
	ctx := context.Background()
	now := time.Now().UTC().Format(time.RFC3339)
	for _, id := range []string{"t1", "t2"} {
		if err := db.CreateTask(ctx, store.Task{ID: id, Title: "Task", Status: "Doing", CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	design := func(id, task, title string, revision int) {
		t.Helper()
		d := store.Design{ID: id, TaskID: task, Name: id, Title: title, Status: "proposed", LatestRevision: revision, SourceBundlePath: "/host/bundle"}
		if err := db.InsertDesignRevision(ctx, d, store.DesignRevision{ID: id + "-r", DesignID: id, Revision: revision, ManifestJSON: "{}"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	design("dz-1", "t1", "Checkout", 2)
	design("dz-2", "t2", "Elsewhere", 1)

	activity, err := NewBoardService(db, nil).(TaskActivityService).TaskActivity(ctx, "t1")
	if err != nil {
		t.Fatal(err)
	}
	if len(activity.Designs) != 1 {
		t.Fatalf("designs = %+v", activity.Designs)
	}
	d := activity.Designs[0]
	if d.ID != "dz-1" || d.Title != "Checkout" || d.Status != "proposed" || d.Revision != 2 {
		t.Fatalf("design = %+v", d)
	}
}

// Related work draws each run's steps and names it by its workflow, so the
// activity carries both: the top-level steps, as the runs list has them, and
// the workflow's own title, else its name.
func TestTaskActivityGivesEachRunItsStepsAndItsWorkflowsTitle(t *testing.T) {
	t.Parallel()
	db := newActivityStore(t, "card")
	ctx := context.Background()
	titled := activityRun("wr-titled", "card", "")
	titled.DefinitionJSON = `{"title":"Ticket to merged PR"}`
	steps := []store.WorkflowStep{
		{RunID: "wr-titled", StepID: "plan", Title: "Plan", ExecutorType: "agent.run", DefinitionJSON: "{}", Status: "succeeded"},
		{RunID: "wr-titled", StepID: "build", Title: "Build", StepOrder: 1, ExecutorType: "agent.run", DefinitionJSON: "{}", Status: "pending"},
	}
	if err := db.CreateWorkflowRun(ctx, titled, steps); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateWorkflowRun(ctx, activityRun("wr-bare", "card", ""), activitySteps("wr-bare")); err != nil {
		t.Fatal(err)
	}
	activity, err := NewBoardService(db, nil).(TaskActivityService).TaskActivity(ctx, "card")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]TaskWorkflowActivity{}
	for _, run := range activity.WorkflowRuns {
		got[run.Run.ID] = run
	}
	titledRun := got["wr-titled"]
	if titledRun.Workflow != "Ticket to merged PR" || len(titledRun.Run.Steps) != 2 || titledRun.Run.Steps[0].Title != "Plan" || titledRun.Run.Steps[1].Status != "pending" {
		t.Errorf("titled run: workflow %q, steps %+v", titledRun.Workflow, titledRun.Run.Steps)
	}
	if bare := got["wr-bare"]; bare.Workflow != "flow" || len(bare.Run.Steps) != 1 {
		t.Errorf("bare run: workflow %q, steps %+v", bare.Workflow, bare.Run.Steps)
	}
}
