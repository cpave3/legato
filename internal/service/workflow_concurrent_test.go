package service

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

const concurrentOver = `schema_version: 2
name: independent
title: Independent checks
steps:
  - id: each
    loop: {over: [a, b, c], concurrency: 2}
    steps:
      - id: ask
        type: task.context
        with: {task: "${{ workflow.task }}", item: "${{ loop.item }}"}
        outputs: {answer: {type: string}}
      - id: collect
        type: task.context
        with: {task: "${{ workflow.task }}", answer: "${{ steps.ask.outputs.answer }}"}
        outputs: {value: {type: string}}
    outputs:
      value: {type: string, value: "${{ steps.collect.outputs.value }}"}
  - id: join
    type: task.context
    with: {task: "${{ workflow.task }}", results: "${{ steps.each.outputs.results }}"}
`

func waitingChecks() *funcExecutor {
	return &funcExecutor{typeName: "task.context", run: func(step ResolvedWorkflowStep, _ int) (WorkflowExecutionResult, error) {
		if step.With["item"] != nil {
			return WorkflowExecutionResult{Status: WorkflowStepWaiting}, nil
		}
		return succeeded(map[string]any{"value": step.With["answer"]})
	}}
}

func TestConcurrentOverRefillsAndJoinsInInputOrder(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	checks := waitingChecks()
	svc, db := controlService(t, checks)
	view, err := svc.Start(ctx, loopDefinition(t, concurrentOver), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(checks.starts) != 2 {
		t.Fatalf("want two independent checks waiting, got %d", len(checks.starts))
	}
	for _, i := range []int{1, 2, 0} {
		svc = NewWorkflowService(db, []WorkflowExecutor{checks})
		svc.ReconcileLoops(ctx)
		asks := checks.startsOf("ask")
		if len(asks) != map[int]int{1: 2, 2: 3, 0: 3}[i] || len(checks.startsOf("join")) != 0 {
			t.Fatalf("before completing %d: starts %v", i, checks.starts)
		}
		ask := asks[i]
		if ask.StepID != fmt.Sprintf("each/%d/ask", i) || ask.With["item"] != string("abc"[i]) || stepOf(t, view, ask.StepID).Status != "waiting" {
			t.Fatalf("pass %d: %+v", i, ask)
		}
		view, err = svc.CompleteWaiting(ctx, view.Run.ID, ask.StepID, ask.AttemptID, map[string]any{"answer": ask.With["item"]})
		if err != nil {
			t.Fatal(err)
		}
		if i == 1 && len(checks.startsOf("ask")) != 3 {
			t.Fatal("did not refill immediately")
		}
	}
	joins := checks.startsOf("join")
	if view.Run.Status != "succeeded" || len(joins) != 1 {
		t.Fatalf("run %s, joins %v", view.Run.Status, joins)
	}
	for i, result := range joins[0].With["results"].([]any) {
		if result.(map[string]any)["value"] != string("abc"[i]) {
			t.Fatalf("result %d: %v", i, result)
		}
	}
}

func TestConcurrentOverPauseRetainsSiblingAndRetriesInPlace(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	checks := waitingChecks()
	svc, _ := controlService(t, checks)
	view, err := svc.Start(ctx, loopDefinition(t, concurrentOver), nil)
	if err != nil {
		t.Fatal(err)
	}
	first, other := checks.starts[0], checks.starts[1]
	view, err = svc.FailWaiting(ctx, first.RunID, first.StepID, first.AttemptID, "oops")
	if err != nil || view.Run.Status != "waiting" || view.Run.CurrentStepID != first.StepID {
		t.Fatalf("pause: %v, %v", view, err)
	}
	view, err = svc.CompleteWaiting(ctx, other.RunID, other.StepID, other.AttemptID, map[string]any{"answer": "b"})
	if err != nil || view.Run.Status != "waiting" || len(checks.starts) != 2 {
		t.Fatalf("sibling: %v %v", view, err)
	}
	view, err = svc.Retry(ctx, first.RunID, first.StepID, false)
	if err != nil {
		t.Fatal(err)
	}
	asks := checks.startsOf("ask")
	if len(asks) != 4 || asks[2].StepID != first.StepID || asks[2].AttemptID == first.AttemptID || asks[3].With["item"] != "c" || stepOf(t, view, "each/1/collect").Status != "succeeded" {
		t.Fatalf("retry %v", asks)
	}
}

func TestConcurrentOverFailurePolicy(t *testing.T) {
	for _, policy := range []string{"continue", "fail", "pause"} {
		t.Run(policy, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			checks := waitingChecks()
			svc, _ := controlService(t, checks)
			source := strings.Replace(concurrentOver, "concurrency: 2", "concurrency: 2, on_failure: "+policy, 1)
			source = strings.Replace(source, "id: collect", "id: collect\n        if: {field: loop.index, in: [1, 2]}", 1)
			_, err := svc.Start(ctx, loopDefinition(t, source), nil)
			if err != nil {
				t.Fatal(err)
			}
			first, other := checks.starts[0], checks.starts[1]
			view, err := svc.FailWaiting(ctx, first.RunID, first.StepID, first.AttemptID, "boom")
			if err != nil {
				t.Fatal(err)
			}
			if policy == "pause" {
				view, err = svc.SkipStep(ctx, first.RunID, first.StepID)
				if err != nil {
					t.Fatal(err)
				}
			}
			if policy == "fail" {
				if len(checks.starts) != 2 || view.Run.Status != "running" {
					t.Fatal("must drain the in-flight check without dispatching another")
				}
				view, err = svc.CompleteWaiting(ctx, other.RunID, other.StepID, other.AttemptID, map[string]any{"answer": "b"})
				if err != nil || view.Run.Status != "failed" || view.Run.CurrentStepID != "each" || len(checks.starts) != 2 {
					t.Fatalf("fail after drain: %v %v", view, err)
				}
				view, err = svc.Retry(ctx, first.RunID, "each", false)
				if err != nil {
					t.Fatal(err)
				}
			}
			if len(checks.startsOf("ask")) != 3 {
				t.Fatalf("no refill on %s", policy)
			}
			for _, ask := range checks.startsOf("ask")[1:] {
				if stepOf(t, view, ask.StepID).Status == "waiting" {
					view, err = svc.CompleteWaiting(ctx, ask.RunID, ask.StepID, ask.AttemptID, map[string]any{"answer": ask.With["item"]})
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			if view.Run.Status != "succeeded" || len(checks.startsOf("join")) != 1 {
				t.Fatal("did not join")
			}
			results := loopOutputs(t, view, "each")["results"].([]any)
			want := "failed"
			if policy == "pause" {
				want = "skipped"
			}
			if len(results) != 3 || results[0].(map[string]any)["status"] != want {
				t.Fatalf("results %v", results)
			}
		})
	}
}

const scratchRounds = `schema_version: 2
name: rounds
title: Review rounds
steps:
  - id: round
    loop: {repeat: true, max: 2}
    steps:
      - id: reviews
        loop: {over: [red, blue, green], concurrency: 2}
        steps:
          - id: ask
            type: agent.run
            with: {agent: pi, scratch: true, prompt: "Review ${{ loop.item }}"}
            outputs: {questions: {type: json}}
        outputs:
          questions: {type: json, value: "${{ steps.ask.outputs.questions }}"}
      - id: author
        type: agent.run
        with: {agent: codex, scratch: true, prompt: "Resolve ${{ steps.reviews.outputs.results }}"}
`

func TestConcurrentOverScratchRounds(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	_, db := controlService(t)
	agents := newFakeRefineAgents(t, db)
	agents.executions = true
	executor := NewAgentRunExecutor(agents)
	executor.SetScratchRoot(t.TempDir())
	svc := NewWorkflowService(db, []WorkflowExecutor{executor})
	view, err := svc.Start(ctx, loopDefinition(t, scratchRounds), nil)
	if err != nil {
		t.Fatal(err)
	}
	for round := range 2 {
		base := round * 4
		if len(agents.spawns) != base+2 {
			t.Fatalf("round %d: %d starts (%s)", round, len(agents.spawns), view.Run.Status)
		}
		for _, i := range []int{1, 2, 0} {
			spawn := agents.spawns[base+i]
			opts := spawn.opts
			path := fmt.Sprintf("round/%d/reviews/%d/ask", round, i)
			if !IsNamedSlot(opts.Slot) || opts.ExtraEnv["LEGATO_WORKFLOW_STEP_ID"] != path || !strings.Contains(opts.Assignment, "Review "+[]string{"red", "blue", "green"}[i]) || filepath.Base(opts.WorkingDir) != opts.WorkflowAttemptID {
				t.Fatalf("review %s slot %q dir %q", path, opts.Slot, opts.WorkingDir)
			}
			if i == 1 && (agents.spawns[base].session.ID == spawn.session.ID || agents.spawns[base].opts.Slot == opts.Slot || agents.spawns[base].opts.WorkingDir == opts.WorkingDir) {
				t.Fatal("reviews shared a session, slot or directory")
			}
			svc = NewWorkflowService(db, []WorkflowExecutor{executor})
			view, err = svc.Complete(ctx, view.Run.ID, path, opts.WorkflowAttemptID, map[string]string{"questions": fmt.Sprintf(`["q%d"]`, i)}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if i != 0 && len(agents.spawns) != base+3 {
				t.Fatal("author started early or refill missing")
			}
		}
		if len(agents.spawns) != base+4 {
			t.Fatal("expected one author")
		}
		author := agents.spawns[base+3].opts
		a, b, c := strings.Index(author.Assignment, "q0"), strings.Index(author.Assignment, "q1"), strings.Index(author.Assignment, "q2")
		if a < 0 || b <= a || c <= b || IsNamedSlot(author.Slot) {
			t.Fatalf("author %q", author.Assignment)
		}
		view, err = svc.Complete(ctx, view.Run.ID, fmt.Sprintf("round/%d/author", round), author.WorkflowAttemptID, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
	}
	if view.Run.Status != "succeeded" || len(agents.spawns) != 8 {
		t.Fatal("rounds did not settle")
	}
}

func TestConcurrentOverRecordedResultAndCancel(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newLaunchStepFixture(t)
	executor := NewAgentRunExecutor(f.runner)
	executor.SetScratchRoot(t.TempDir())
	host := func() *WorkflowService { return NewWorkflowService(f.store, []WorkflowExecutor{executor}) }
	source := strings.ReplaceAll(scratchRounds, "agent: pi, ", "")
	view, err := host().Start(ctx, loopDefinition(t, source), nil)
	if err != nil {
		t.Fatal(err)
	}
	if f.launches() != 2 {
		t.Fatalf("expected two launches, got %d: %+v", f.launches(), view.Attempts)
	}
	cli := host()
	cli.SetRecordOnly()
	for _, a := range view.Attempts {
		if a.Path == "round/0/reviews/1/ask" {
			if _, err := cli.Complete(ctx, a.RunID, a.Path, a.ID, map[string]string{"questions": "[]"}, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	restored := host()
	restored.ReconcileLoops(ctx)
	if f.launches() != 2 {
		t.Fatal("refilled before the previous agent finished")
	}
	if _, err := restored.AdvanceDue(ctx); err != nil {
		t.Fatal(err)
	}
	if f.launches() != 3 {
		t.Fatal("missing refill after recorded completion")
	}
	view, err = restored.Cancel(ctx, view.Run.ID, "cancelled")
	if err != nil {
		t.Fatal(err)
	}
	restored.ReconcileLoops(ctx)
	if f.launches() != 3 || view.Run.Status != "cancelled" {
		t.Fatal("launch after cancel")
	}
	for _, a := range view.Attempts {
		if a.ExecutorType != "agent.run" {
			continue
		}
		if _, err := f.store.GetAgentSessionInSlot(ctx, a.TaskID, a.ID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("orphan %s: %v", a.Path, err)
		}
		if _, err := restored.Complete(ctx, a.RunID, a.Path, a.ID, nil, nil); !errors.Is(err, store.ErrWorkflowStateConflict) {
			t.Fatalf("late completion of %s: %v", a.Path, err)
		}
	}
}

func TestConcurrentOverLimits(t *testing.T) {
	for _, tc := range []struct {
		over  string
		count int
		end   string
	}{
		{"[]", 0, "items"}, {"[a]", 1, "items"}, {"[a, a, b, c]", 2, "max"},
	} {
		t.Run(tc.over, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			source := strings.Replace(concurrentOver, "[a, b, c]", tc.over+", max: 2, key: \"${{ loop.item }}\"", 1)
			checks := waitingChecks()
			svc, _ := controlService(t, checks)
			view, err := svc.Start(ctx, loopDefinition(t, source), nil)
			if err != nil {
				t.Fatal(err)
			}
			asks := checks.startsOf("ask")
			if len(asks) != tc.count {
				t.Fatalf("checks = %d", len(asks))
			}
			for i, a := range asks {
				if a.With["item"] != string("ab"[i]) {
					t.Fatal("duplicate item")
				}
				view, err = svc.CompleteWaiting(ctx, a.RunID, a.StepID, a.AttemptID, map[string]any{"answer": "ok"})
				if err != nil {
					t.Fatal(err)
				}
			}
			if view.Run.Status != "succeeded" || loopOutputs(t, view, "each")["ended_by"] != tc.end || len(checks.startsOf("join")) != 1 {
				t.Fatalf("end: %+v", view.Run)
			}
		})
	}
}

// Two hosts hear completions together. Both have authority to refill,
// but only one may start the last reviewer or the author.
func TestConcurrentOverTwoHosts(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	_, db := controlService(t)
	agents := newFakeRefineAgents(t, db)
	agents.executions = true
	executor := NewAgentRunExecutor(agents)
	executor.SetScratchRoot(t.TempDir())
	host := func() *WorkflowService { return NewWorkflowService(db, []WorkflowExecutor{executor}) }
	view, err := host().Start(ctx, loopDefinition(t, scratchRounds), nil)
	if err != nil {
		t.Fatal(err)
	}
	first := append([]refineSpawn(nil), agents.spawns...)
	if len(first) != 2 {
		t.Fatal("missing reviews")
	}
	start := make(chan struct{})
	errs := make(chan error, 2)
	for _, spawn := range first {
		go func() {
			<-start
			_, err := host().Complete(ctx, view.Run.ID, spawn.opts.ExtraEnv["LEGATO_WORKFLOW_STEP_ID"], spawn.opts.WorkflowAttemptID, map[string]string{"questions": "[]"}, nil)
			errs <- err
		}()
	}
	close(start)
	for range first {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	if len(agents.spawns) != 3 {
		t.Fatalf("refilled %d times", len(agents.spawns)-2)
	}
	cli := host()
	cli.SetRecordOnly()
	last := agents.spawns[2].opts
	if _, err := cli.Complete(ctx, view.Run.ID, last.ExtraEnv["LEGATO_WORKFLOW_STEP_ID"], last.WorkflowAttemptID, map[string]string{"questions": "[]"}, nil); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		go func() { _, err := host().AdvanceDue(ctx); errs <- err }()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	if len(agents.spawns) != 4 || agents.spawns[3].opts.ExtraEnv["LEGATO_WORKFLOW_STEP_ID"] != "round/0/author" {
		t.Fatal("expected one author")
	}
}

// A different host can receive a completion while cancellation is still
// talking to the first agent. No slot may survive the cancelled run.
type completingOnCancel struct {
	*WorkflowAgentRunner
	complete func()
}

func (r *completingOnCancel) KillAgent(ctx context.Context, id string) error {
	if r.complete != nil {
		complete := r.complete
		r.complete = nil
		complete()
	}
	return r.WorkflowAgentRunner.KillAgent(ctx, id)
}

func TestConcurrentOverCancelRacingRefill(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f := newLaunchStepFixture(t)
	runner := &completingOnCancel{WorkflowAgentRunner: f.runner}
	executor := NewAgentRunExecutor(runner)
	executor.SetScratchRoot(t.TempDir())
	svc := NewWorkflowService(f.store, []WorkflowExecutor{executor})
	view, err := svc.Start(ctx, loopDefinition(t, strings.ReplaceAll(scratchRounds, "agent: pi, ", "")), nil)
	if err != nil {
		t.Fatal(err)
	}
	runner.complete = func() {
		for _, a := range view.Attempts {
			if a.Path == "round/0/reviews/1/ask" {
				_, err := svc.Complete(ctx, a.RunID, a.Path, a.ID, map[string]string{"questions": "[]"}, nil)
				if err != nil && !errors.Is(err, store.ErrWorkflowStateConflict) {
					t.Error(err)
				}
			}
		}
	}
	ended, err := svc.Cancel(ctx, view.Run.ID, "cancelled")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range ended.Attempts {
		if a.ExecutorType == "agent.run" {
			if _, err := f.store.GetAgentSessionInSlot(ctx, a.TaskID, a.ID); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("orphan %s: %v", a.Path, err)
			}
		}
	}
}
