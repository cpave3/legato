package store

import (
	"context"
	"testing"
	"time"
)

func startRunAt(t *testing.T, s *Store, id, workflow, status, createdAt string) {
	t.Helper()
	ctx := context.Background()
	if err := s.CreateWorkflowRun(ctx, WorkflowRun{ID: id, WorkflowName: workflow, WorkflowTitle: workflow, DefinitionSource: "test", DefinitionDigest: id, DefinitionJSON: `{}`, InputsJSON: `{}`, Status: status, CurrentStepID: "a"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE workflow_runs SET created_at = ? WHERE id = ?`, createdAt, id); err != nil {
		t.Fatal(err)
	}
}

func TestLatestWorkflowRunsIsTheNewestRunOfEachWorkflow(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	startRunAt(t, s, "old", "triage", "failed", "2026-11-01 09:00:00")
	startRunAt(t, s, "new", "triage", "succeeded", "2026-11-25 09:00:00")
	startRunAt(t, s, "only", "rotate-tokens", "succeeded", "2026-10-01 09:00:00")
	runs, err := s.LatestWorkflowRuns(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, run := range runs {
		got[run.WorkflowName] = run.ID
	}
	if len(runs) != 2 || got["triage"] != "new" || got["rotate-tokens"] != "only" {
		t.Fatalf("latest = %v", got)
	}
}

func TestWorkflowRunsSinceListsEachRunsWorkflowStatusAndStart(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	startRunAt(t, s, "before", "triage", "succeeded", "2026-11-18 23:59:59")
	startRunAt(t, s, "after", "triage", "failed", "2026-11-19 00:00:00")
	marks, err := s.WorkflowRunsSince(context.Background(), time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if len(marks) != 1 || marks[0] != (WorkflowRunMark{WorkflowName: "triage", Status: "failed", CreatedAt: "2026-11-19T00:00:00Z"}) {
		t.Fatalf("marks = %+v", marks)
	}
}

func TestWorkflowRunCountsGivesEachWorkflowsTotalRecentAndActiveRuns(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	startRunAt(t, s, "old", "triage", "succeeded", "2026-09-01 09:00:00")
	startRunAt(t, s, "recent-failed", "triage", "failed", "2026-11-20 09:00:00")
	startRunAt(t, s, "recent-running", "triage", "running", "2026-11-28 09:00:00")
	startRunAt(t, s, "waiting", "review-loop", "waiting", "2026-11-28 10:00:00")
	startRunAt(t, s, "stopped", "review-loop", "stopped", "2026-11-28 11:00:00")
	startRunAt(t, s, "cancelled", "review-loop", "cancelled", "2026-08-01 11:00:00")
	counts, err := s.WorkflowRunCounts(context.Background(), time.Date(2026, 10, 30, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]WorkflowRunCount{
		"triage":      {Total: 3, Recent: 2, Active: 1},
		"review-loop": {Total: 3, Recent: 2, Active: 1},
	}
	if len(counts) != len(want) {
		t.Fatalf("counts = %+v", counts)
	}
	for name, w := range want {
		if counts[name] != w {
			t.Errorf("%s = %+v, want %+v", name, counts[name], w)
		}
	}
}
