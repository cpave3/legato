package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// Waits on the Reeve that agents already finished were left open by every
// Legato before LEG-1026 (a final report opened one); the migration ends
// them, saying why, and leaves the wait of an agent still at work. Not
// parallel: NewBefore swaps the migrations every store opens with.
func TestTheMigrationEndsTheReeveWaitsOfFinishedAgents(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legato.db")
	old, err := NewBefore(path, "_reeve_waits_clear_finished.sql")
	if err != nil {
		t.Fatal(err)
	}
	asked := time.Now().UTC().Add(-3 * time.Hour)
	for task, stage := range map[string]string{"done-1": WorkStageFinished, "busy-1": WorkStageImplementing} {
		createTestTask(t, old, task)
		nativeSessionOwner(t, old, task, "claude-code", "ex-"+task, nil)
		if _, err := old.SetWorkStage(ctx, WorkStage{
			WorkStagePlace: WorkStagePlace{TaskID: task, Slot: SlotMain}, Stage: stage, Source: WorkStageSourceAgent, ExecutionID: "ex-" + task,
		}); err != nil {
			t.Fatal(err)
		}
		if err := old.OpenReeveWait(ctx, task, "ex-"+task, asked); err != nil {
			t.Fatal(err)
		}
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	reason := func(execution string) (cleared bool, why string) {
		t.Helper()
		var row struct {
			Cleared string `db:"cleared_at"`
			Reason  string `db:"clear_reason"`
		}
		if err := s.db.Get(&row, `SELECT COALESCE(cleared_at, '') AS cleared_at, clear_reason FROM reeve_waits WHERE execution_id = ?`, execution); err != nil {
			t.Fatal(err)
		}
		return row.Cleared != "", row.Reason
	}
	if cleared, why := reason("ex-done-1"); !cleared || why != ReeveWaitFinished {
		t.Fatalf("the finished agent's wait: cleared %v, reason %q", cleared, why)
	}
	if cleared, _ := reason("ex-busy-1"); cleared {
		t.Fatal("the migration ended the wait of an agent still at work")
	}
}
