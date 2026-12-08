package service

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// A capture forgets an execution once its watch ends, so a long-lived
// Legato holds nothing for the agents that ended (review of LEG-906).
func TestACaptureForgetsAnExecutionWhenItsWatchEnds(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db, _ := openCaptureStore(t)
	if err := db.RecordToolCapture(ctx, "ex-1", true); err != nil {
		t.Fatal(err)
	}
	stream := newRingStream(2000)
	capture := NewToolCallCapture(db)
	var running atomic.Bool
	running.Store(true)
	endpoint, session := "http://127.0.0.1:1/x", "task-1"
	watcher := NewApprovalWatcher(NewApprovalService(db, ApprovalServiceOptions{}), &recordingInteraction{}, ApprovalWatcherOptions{
		Sessions: func(context.Context) ([]store.AgentSession, error) {
			status := "running"
			if !running.Load() {
				status = "dead"
			}
			return []store.AgentSession{{TaskID: "task-1", ExecutionID: "ex-1", Status: status, AgentKind: "fake", ChimeraEndpoint: &endpoint, ChimeraSessionID: &session}}, nil
		},
		Stream: stream, ToolCalls: capture, RetryDelay: time.Millisecond,
	})
	t.Cleanup(watcher.Stop)
	watcher.Reconcile(ctx)
	<-stream.opened
	stream.emit("tool_call_start", 1000, map[string]any{"callId": "c1", "name": "bash"})
	callsSoon(t, db, 1, nil)
	if n := capture.followed(); n != 1 {
		t.Fatalf("%d executions followed, want 1", n)
	}

	running.Store(false)
	watcher.Reconcile(ctx)

	deadline := time.Now().Add(2 * time.Second)
	for capture.followed() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("the capture still holds the execution whose watch ended")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
