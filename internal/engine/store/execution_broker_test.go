package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestABrokerTokenHashResolvesToItsRunningExecution(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	start := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	if err := s.CreateExecution(ctx, executionAt("ex-a", "task-a", start)); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateExecution(ctx, executionAt("ex-b", "task-b", start)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetExecutionBrokerToken(ctx, "ex-a", "hash-a"); err != nil {
		t.Fatal(err)
	}
	got, err := s.ExecutionByBrokerToken(ctx, "hash-a")
	if err != nil || got.ID != "ex-a" || got.TaskID != "task-a" {
		t.Fatalf("resolved = %+v, %v", got, err)
	}
	if _, err := s.ExecutionByBrokerToken(ctx, "hash-b"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown hash: %v", err)
	}
	if _, err := s.ExecutionByBrokerToken(ctx, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty hash: %v", err)
	}
	if err := s.TerminalizeExecutionAt(ctx, "ex-a", ExecutionCancelled, start.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ExecutionByBrokerToken(ctx, "hash-a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a terminal execution still resolves: %v", err)
	}
}

// An execution's eval mark (LEG-921) is shadow or eval, set once at spawn:
// it reads back, it cannot be changed or cleared, and a marked execution is
// an eval execution whatever task it concerns.
func TestAnExecutionsEvalMarkIsSetOnceAndMakesItAnEvalExecution(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	for _, id := range []string{"ex-shadow", "ex-eval", "ex-plain"} {
		if err := s.CreateExecution(ctx, executionAt(id, "task-real", start)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetExecutionEvalMark(ctx, "ex-shadow", ExecutionEvalShadow); err != nil {
		t.Fatal(err)
	}
	if err := s.SetExecutionEvalMark(ctx, "ex-eval", ExecutionEvalTrial); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"ex-shadow": "shadow", "ex-eval": "eval", "ex-plain": "", "ex-unknown": ""} {
		if got, err := s.ExecutionEvalMark(ctx, id); err != nil || got != want {
			t.Errorf("%s mark = %q, %v; want %q", id, got, err, want)
		}
	}
	if err := s.SetExecutionEvalMark(ctx, "ex-shadow", ExecutionEvalTrial); err == nil {
		t.Error("a shadow's mark was changed to eval")
	}
	if err := s.SetExecutionEvalMark(ctx, "ex-shadow", ExecutionEvalShadow); err != nil {
		t.Errorf("setting the same mark again: %v", err)
	}
	if err := s.SetExecutionEvalMark(ctx, "ex-plain", "judge"); err == nil {
		t.Error("an unknown mark was set")
	}
	if err := s.SetExecutionEvalMark(ctx, "ex-plain", ""); err == nil {
		t.Error("an empty mark was set")
	}
	if err := s.SetExecutionEvalMark(ctx, "ex-missing", ExecutionEvalShadow); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown execution: %v", err)
	}
	marked, err := s.ListEvalMarked(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, id := range marked.Executions {
		got[id] = true
	}
	if !got["ex-shadow"] || !got["ex-eval"] || got["ex-plain"] {
		t.Fatalf("eval executions = %v", marked.Executions)
	}
}
