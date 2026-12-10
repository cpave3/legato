package server

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

// LEG-1052: a card's reviewer slot's row in /api/agents has its own working
// time and activity timeline, and its main row does not count them.
func TestAgentListGivesANamedSlotsRowItsOwnTimeAndTimeline(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "slots.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	if err := db.UpsertTask(ctx, store.Task{ID: "T-1", Title: "Task", Status: "Doing", Priority: "medium"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	start := func(slot, executionID string, from, to time.Time) {
		t.Helper()
		session := store.AgentSession{TaskID: "T-1", Slot: slot, AgentKind: "chimera", TmuxSession: "legato-" + service.AgentSlotKey("T-1", slot), Status: "running"}
		id, err := db.InsertAgentSessionReturningID(ctx, session)
		if err != nil {
			t.Fatal(err)
		}
		sessionID := int(id)
		if err := db.CreateExecution(ctx, store.Execution{ID: executionID, Kind: store.ExecutionInteractive, Status: store.ExecutionRunning,
			TaskID: "T-1", ExecutionTaskID: "T-1", AgentSessionID: &sessionID, Slot: slot, StartedAt: from}); err != nil {
			t.Fatal(err)
		}
		if err := db.RecordExecutionActivityAt(ctx, executionID, store.ActivityWorking, "", from); err != nil {
			t.Fatal(err)
		}
		if err := db.RecordExecutionActivityAt(ctx, executionID, "", "", to); err != nil {
			t.Fatal(err)
		}
	}
	start(store.SlotMain, "ex-main", now.Add(-8*time.Minute), now.Add(-7*time.Minute))
	start("reviewer", "ex-reviewer", now.Add(-3*time.Minute), now.Add(-30*time.Second))

	agents := service.NewAgentService(db, &mockTmuxManager{}, t.TempDir(), service.AgentServiceOptions{DisablePeerAwareness: true})
	srv := New(&mockBoardService{}, agents, nil, ":0")
	rec := groupsRequest(t, srv, http.MethodGet, "/api/agents", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/agents = %d: %s", rec.Code, rec.Body.String())
	}
	var rows []AgentResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	byID := map[string]AgentResponse{}
	for _, row := range rows {
		byID[row.TaskID] = row
	}
	reviewer, main := byID["T-1_reviewer"], byID["T-1"]
	if reviewer.WorkingSeconds != 150 {
		t.Fatalf("reviewer working_seconds = %v, want 150 (rows %+v)", reviewer.WorkingSeconds, byID)
	}
	if main.WorkingSeconds != 60 {
		t.Fatalf("main working_seconds = %v, want 60: not the reviewer's", main.WorkingSeconds)
	}
	working := 0
	for _, state := range reviewer.StateTimeline {
		if state == store.ActivityWorking {
			working++
		}
	}
	if working == 0 {
		t.Fatalf("reviewer state_timeline = %#v, want working buckets", reviewer.StateTimeline)
	}
}
