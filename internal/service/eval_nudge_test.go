package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// An eval's task is never nudged by the operator or the Reeve: a trial
// behaves as real work does without anyone's hand on it (spec LEG-905
// story 73).
func TestAnEvalTaskIsNeverNudged(t *testing.T) {
	t.Parallel()
	f := newNudgeFixture(t)
	f.quiet(20 * time.Minute)
	f.sweepAll()
	f.wantState("card", WorkStalledNudge)
	f.ok(MarkEval(context.Background(), f.db, "card", EvalMark{Eval: "health", Trial: "et-1"}))
	for _, by := range []string{WorkFromOperator, WorkFromReeve} {
		err := f.nudge(by)
		if !errors.Is(err, ErrNudgeNotAllowed) || !strings.Contains(err.Error(), "eval") {
			t.Fatalf("%s nudged an eval task: %v", by, err)
		}
	}
	f.log.want(t)
}

// Agent lists tag an eval's agents: one on an eval task, and one whose
// execution an eval marked.
func TestAgentListsTagEvalAgents(t *testing.T) {
	t.Parallel()
	svc, s, _ := newTestAgentService(t)
	ctx := context.Background()
	createTask(t, s, "REAL-1")
	createTask(t, s, "EVAL-1")
	if err := MarkEval(ctx, s, "EVAL-1", EvalMark{Eval: "health", Trial: "et-1"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"REAL-1", "EVAL-1"} {
		if err := svc.SpawnAgent(ctx, id, 0, 0); err != nil {
			t.Fatal(err)
		}
	}
	agents, err := svc.ListAgents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, agent := range agents {
		got[agent.TaskID] = agent.Eval
	}
	if !got["EVAL-1"] || got["REAL-1"] {
		t.Fatalf("eval tags = %v, want only EVAL-1", got)
	}
}
