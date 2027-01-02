package service

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

func TestReeveSelectiveWatchSurvivesRestart(t *testing.T) {
	t.Parallel()
	f := newWatchFixture(t)
	ctx := t.Context()
	const run = "wr-round"
	createTask(t, f.db, "round-task")
	var got string
	var steps []store.WorkflowStep
	for i := 1; i <= 25; i++ {
		steps = append(steps, store.WorkflowStep{RunID: run, Path: fmt.Sprintf("round/1/tickets/%d/review", i), StepID: "review", StepOrder: i, ExecutorType: "agent.run", Status: "pending", DefinitionJSON: `{"on_failure":"pause"}`})
	}
	if err := f.db.CreateWorkflowRun(ctx, store.WorkflowRun{ID: run, TaskID: "round-task", WorkflowName: "round", Status: "running", CurrentStepID: steps[0].Path}, steps); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []store.RunWatch{{RunID: run, Event: "completion"}, {RunID: run, Event: "review_failure", Path: steps[5].Path}, {RunID: run, Event: "step_finished", Path: steps[24].Path}} {
		if err := WatchRun(ctx, f.db, sub); err != nil {
			t.Fatal(err)
		}
	}
	f.watchAll(t, f.task, WatchError)
	for i, s := range steps {
		next := ""
		if i < 24 {
			next = steps[i+1].Path
		}
		a := store.WorkflowStepAttempt{ID: fmt.Sprintf("wa-%d", i), RunID: run, Path: s.Path, StepID: s.StepID, AttemptNumber: 1, Status: "running", ExecutorType: s.ExecutorType}
		if err := f.db.StartWorkflowStepAttempt(ctx, a, "{}"); err != nil {
			t.Fatal(err)
		}
		if i == 5 {
			if err := f.db.FailWorkflowStep(ctx, run, s.Path, a.ID, "review failed"); err != nil {
				t.Fatal(err)
			}
			f.watch.Check(ctx)
			f.watch = f.newWatcher()
			if err := f.db.ResetWorkflowStepForRetry(ctx, run, s.Path); err != nil {
				t.Fatal(err)
			}
			a.ID = "wa-retry"
			a.AttemptNumber++
			if err := f.db.StartWorkflowStepAttempt(ctx, a, "{}"); err != nil {
				t.Fatal(err)
			}
		}
		if err := f.db.CompleteWorkflowStep(ctx, run, s.Path, a.ID, "{}", next); err != nil {
			t.Fatal(err)
		}
		got += f.after(t, time.Second)
	}
	f.watch = f.newWatcher()
	got += f.after(t, time.Minute)
	got += f.after(t, time.Minute)
	for _, want := range []string{"completion succeeded", "review_failure failed", "step_finished succeeded", "wa-24", "/workflows/runs/wr-round"} {
		if !strings.Contains(got, want) {
			t.Fatal(got)
		}
	}
	if strings.Count(got, "completion succeeded") != 1 || strings.Count(got, "review_failure failed") != 1 {
		t.Fatal(got)
	}
	if left, err := f.db.RunWatches(ctx); err != nil || len(left) > 0 {
		t.Fatal(left, err)
	}
	if _, err := f.db.GetReeveWatch(ctx, f.task); err != nil {
		t.Fatal(err)
	}
}

func TestReeveWaitOnlyTellsOpenPromptOnce(t *testing.T) {
	t.Parallel()
	f := newWatchFixture(t)
	ctx := t.Context()
	f.watchAll(t, f.task, WatchWaiting)
	for _, id := range []string{"cleared", "genuine"} {
		_, _, err := f.db.InsertApproval(ctx, store.Approval{ID: id, TaskID: f.task, ExecutionID: "ex-" + f.task, Source: ApprovalSourceAgentQuestion, SourceKey: "ex-" + f.task + "/" + id, Title: "Which ticket?"})
		if err != nil {
			t.Fatal(err)
		}
		f.watch.Check(ctx)
		if id == "cleared" {
			if _, err := f.db.CloseApproval(ctx, id, store.ApprovalClose{Status: store.ApprovalWithdrawn}); err != nil {
				t.Fatal(err)
			}
		}
	}
	f.watch = f.newWatcher()
	got := f.after(t, time.Minute) + f.after(t, time.Minute)
	if strings.Count(got, "approval=genuine") != 1 || strings.Contains(got, "cleared") {
		t.Fatal(got)
	}
}

func TestReeveSelectiveCoalescesPromptAcrossWorkAndActivity(t *testing.T) {
	t.Parallel()
	f := newWatchFixture(t)
	ctx := t.Context()
	f.itemIs(t, f.task, WorkBuilding)
	f.watchAll(t, f.task)
	_, _, err := f.db.InsertApproval(ctx, store.Approval{ID: "question", TaskID: f.task, ExecutionID: "ex-" + f.task, Source: ApprovalSourceAgentQuestion, SourceKey: "ex-" + f.task + "/question", Title: "Which ticket?"})
	if err != nil {
		t.Fatal(err)
	}
	f.activity(t, f.task, store.ActivityWaiting)
	f.itemIs(t, f.task, WorkNeedsDecision, func(item *WorkItem) {
		item.Decision = &WorkDecision{Verb: "Answer", Target: "/agents?approval=question"}
	})
	f.watch.Check(ctx)
	if _, err := f.db.CloseApproval(ctx, "question", store.ApprovalClose{Status: store.ApprovalWithdrawn}); err != nil {
		t.Fatal(err)
	}
	f.activity(t, f.task, store.ActivityWorking)
	f.itemIs(t, f.task, WorkBuilding)
	if got := strings.Join(f.settle(t), ""); got != "" {
		t.Fatal(got)
	}
}

func TestReeveSelectiveCancellationAfterInterruption(t *testing.T) {
	t.Parallel()
	f := newWatchFixture(t)
	ctx := t.Context()
	const run = "wr-preview"
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(f.db.CreateWorkflowRun(ctx, store.WorkflowRun{ID: run, WorkflowName: "demo", Status: "running", CurrentStepID: "preview"}, []store.WorkflowStep{{RunID: run, Path: "preview", StepID: "preview", Status: "pending", DefinitionJSON: `{"on_failure":"pause"}`}}))
	for _, event := range []string{"review_failure", "completion"} {
		check(WatchRun(ctx, f.db, store.RunWatch{RunID: run, Event: event}))
	}
	check(f.db.StartWorkflowStepAttempt(ctx, store.WorkflowStepAttempt{ID: "a", RunID: run, Path: "preview", StepID: "preview", Status: "running", AttemptNumber: 1}, "{}"))
	check(f.db.FailWorkflowStep(ctx, run, "preview", "a", "failed to preview"))
	f.watch.Check(ctx)
	f.watch = f.newWatcher()
	check(f.db.ResetWorkflowStepForRetry(ctx, run, "preview"))
	check(f.db.StartWorkflowStepAttempt(ctx, store.WorkflowStepAttempt{ID: "b", RunID: run, Path: "preview", StepID: "preview", Status: "running", AttemptNumber: 2}, "{}"))
	check(f.db.UpdateWorkflowAttemptStatus(ctx, "b", "running", "interrupted", "restart"))
	f.watch.Check(ctx)
	f.watch = f.newWatcher()
	check(f.db.CancelWorkflowRun(ctx, run, "operator cancelled"))
	got := strings.Join(f.settle(t), "")
	if strings.Contains(got, "review_failure") || strings.Count(got, "completion cancelled") != 1 || !strings.Contains(got, "attempt 2 b") {
		t.Fatal(got)
	}
}

func TestReeveSelectiveConcurrentChecksDeliverOnce(t *testing.T) {
	t.Parallel()
	f := newWatchFixture(t)
	ctx := t.Context()
	const run = "wr-concurrent"
	if err := f.db.CreateWorkflowRun(ctx, store.WorkflowRun{ID: run, WorkflowName: "demo", Status: "running"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := WatchRun(ctx, f.db, store.RunWatch{RunID: run, Event: "completion"}); err != nil {
		t.Fatal(err)
	}
	if err := f.db.CancelWorkflowRun(ctx, run, "operator cancelled"); err != nil {
		t.Fatal(err)
	}
	f.watch.Check(ctx) // queue the event while the batch window is open
	f.now = f.now.Add(time.Minute)
	start := make(chan struct{})
	results := make(chan int, 2)
	for range 2 {
		go func() { <-start; results <- f.watch.Check(ctx) }()
	}
	close(start)
	if sent := <-results + <-results; sent != 1 || len(f.told) != 1 || !strings.Contains(f.told[0], "completion cancelled") {
		t.Fatalf("sent %d batches, got %v", sent, f.told)
	}
}
