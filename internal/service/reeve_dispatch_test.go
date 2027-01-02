package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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
		var msg struct{ Content string }
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
			t.Error(err)
		}
		if msg.Content != "[legato reeve] continue" || IsOperatorText(msg.Content) {
			t.Errorf("unexpected Reeve turn %q", msg.Content)
		}
		switch sent.Add(1) {
		case 1:
			w.WriteHeader(http.StatusConflict)
		case 2:
			if r.URL.Query().Get("append") != "true" {
				t.Error("expected busy append")
			}
			w.WriteHeader(http.StatusAccepted)
		case 3:
			http.Error(w, "token=secret123", http.StatusServiceUnavailable)
		default:
			t.Error("unexpected delivery")
		}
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
	if err := send(ctx, req); err == nil || !strings.Contains(err.Error(), "503") || strings.Contains(err.Error(), "secret123") {
		t.Fatalf("expected safe status on delivery failure, got %v", err)
	}
	if err := f.store.TerminalizeExecution(ctx, req.ExecutionID, store.ExecutionLost); err != nil {
		t.Fatal(err)
	}
	if send(ctx, req) == nil || sent.Load() != 3 {
		t.Fatal("delivered after execution ended")
	}
}

func TestReeveDispatchConcurrentBusyRechecksBinding(t *testing.T) {
	f := newSlotFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	createTask(t, f.store, "task-r")
	if err := f.svc.SpawnAgent(ctx, "task-r", 0, 0, AgentSpawnOptions{AgentKind: "codex", WorkingDir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	s, err := f.store.GetAgentSessionInSlot(ctx, "task-r", "main")
	if err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	var posts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch posts.Add(1) {
		case 1:
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
			}
			w.WriteHeader(http.StatusConflict)
		case 2:
			w.WriteHeader(http.StatusAccepted)
		default:
			t.Error("appended to a replaced binding")
		}
	}))
	defer server.Close()
	bind := func(id string) {
		t.Helper()
		if err := f.store.UpdateChimeraDiscoveryForSession(ctx, s.ID, id, server.URL); err != nil {
			t.Fatal(err)
		}
	}
	bind("original")
	send := f.svc.(*agentService).DispatchExact
	req := ExactMessage{TaskID: s.TaskID, Slot: s.Slot, ExecutionID: s.ExecutionID, Content: "continue"}
	result := make(chan error, 1)
	go func() { result <- send(ctx, req) }()
	select {
	case <-started:
	case err := <-result:
		t.Fatalf("first dispatch returned early: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := send(ctx, req); err != nil {
		t.Error(err)
	}
	bind("replacement")
	close(release)
	if err := <-result; err == nil || !strings.Contains(err.Error(), "target changed") || posts.Load() != 2 {
		t.Fatalf("busy retry: %v, posts %d", err, posts.Load())
	}
}
