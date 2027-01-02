package service

import (
	"fmt"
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
