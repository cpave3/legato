package service

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

func TestReeveDispatchPinsSlotAndExecution(t *testing.T) {
	f := newSlotFixture(t)
	ctx := t.Context()
	createTask(t, f.store, "task-s")
	var sent atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/sessions/reviewer/messages" {
			t.Errorf("wrong target %s", r.URL)
		}
		sent.Add(1)
		w.WriteHeader(202)
	}))
	defer server.Close()
	for _, slot := range []string{"main", "reviewer"} {
		if err := f.svc.SpawnAgent(ctx, "task-s", 0, 0, AgentSpawnOptions{AgentKind: "codex", WorkingDir: t.TempDir(), Slot: slot}); err != nil {
			t.Fatal(err)
		}
		s, _ := f.store.GetAgentSessionInSlot(ctx, "task-s", slot)
		if err := f.store.UpdateChimeraDiscoveryForSession(ctx, s.ID, slot, server.URL); err != nil {
			t.Fatal(err)
		}
	}
	reviewer, _ := f.store.GetAgentSessionInSlot(ctx, "task-s", "reviewer")
	req := ExactMessage{TaskID: "task-s", ExecutionID: reviewer.ExecutionID, Slot: "main", Content: "continue"}
	send := f.svc.(*agentService).DispatchExact
	if send(ctx, req) == nil {
		t.Fatal("accepted another slot")
	}
	req.Slot = "reviewer"
	if err := send(ctx, req); err != nil {
		t.Fatal(err)
	}
	if err := f.store.TerminalizeExecution(ctx, req.ExecutionID, store.ExecutionLost); err != nil {
		t.Fatal(err)
	}
	if send(ctx, req) == nil || sent.Load() != 1 {
		t.Fatal("delivered after execution ended")
	}
}
