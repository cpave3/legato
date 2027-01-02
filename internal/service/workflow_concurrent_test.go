package service

import (
	"fmt"
	"strings"
	"testing"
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
