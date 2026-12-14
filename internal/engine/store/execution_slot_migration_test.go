package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// LEG-1052: an execution from before slots were recorded takes the slot of
// its session row when that row is still there, so a running reviewer's row
// has its time and bars from the upgrade on; others stay main. Not
// parallel: NewBefore swaps the migrations every store opens with.
func TestExecutionsFromBeforeSlotsTakeTheirSessionsSlot(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legato.db")
	old, err := NewBefore(path, "_execution_slot.sql")
	if err != nil {
		t.Fatal(err)
	}
	createTestTask(t, old, "task-1")
	start := time.Now().UTC().Add(-5 * time.Minute)
	for _, row := range []struct{ execution, slot string }{{"ex-main", SlotMain}, {"ex-reviewer", "reviewer"}} {
		id, err := old.InsertAgentSessionReturningID(ctx, AgentSession{TaskID: "task-1", Slot: row.slot, AgentKind: "chimera", TmuxSession: "legato-task-1-" + row.slot, Status: "running"})
		if err != nil {
			t.Fatal(err)
		}
		sessionID := int(id)
		if err := old.CreateExecution(ctx, Execution{ID: row.execution, Kind: ExecutionInteractive, Status: ExecutionRunning,
			TaskID: "task-1", ExecutionTaskID: "task-1", AgentSessionID: &sessionID, StartedAt: start}); err != nil {
			t.Fatal(err)
		}
		if err := old.RecordExecutionActivityAt(ctx, row.execution, ActivityWorking, "", start); err != nil {
			t.Fatal(err)
		}
	}
	if err := old.CreateExecution(ctx, Execution{ID: "ex-gone", Kind: ExecutionInteractive, Status: ExecutionRunning, TaskID: "task-1", ExecutionTaskID: "task-1", StartedAt: start}); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	slots := map[string]string{}
	rows, err := s.db.QueryContext(ctx, `SELECT id, slot FROM executions`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, slot string
		if err := rows.Scan(&id, &slot); err != nil {
			t.Fatal(err)
		}
		slots[id] = slot
	}
	if slots["ex-main"] != SlotMain || slots["ex-reviewer"] != "reviewer" || slots["ex-gone"] != SlotMain {
		t.Fatalf("slots after the migration = %v", slots)
	}
	got, err := s.GetAgentStateDurationsBatch(ctx, []AgentPlace{{TaskID: "task-1", Slot: "reviewer"}})
	if err != nil {
		t.Fatal(err)
	}
	if got[AgentPlace{TaskID: "task-1", Slot: "reviewer"}][ActivityWorking] < 4*time.Minute {
		t.Fatalf("reviewer durations after the migration = %#v", got)
	}
}
