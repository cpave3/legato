package main

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

type countingNotifier struct {
	mu    sync.Mutex
	calls int
}

func (n *countingNotifier) Notify(_, _ string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.calls++
	return nil
}
func (n *countingNotifier) Configured() bool      { return true }
func (n *countingNotifier) CanNotify(string) bool { return true }
func (n *countingNotifier) count() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.calls
}

// Two Legato processes on one data folder: only the one holding
// managed-hooks.lock sweeps, and a stop the runner never answered settles
// once (LEG-701).
func TestOnlyTheLockHolderSweepsAndAStopSettlesOnce(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "legato.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx := context.Background()
	if err := db.CreateTask(ctx, store.Task{ID: "task1", Title: "T", Status: "Doing"}); err != nil {
		t.Fatal(err)
	}
	if err := db.UpdateTaskNotifyEnabled(ctx, "task1", true); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertAgentSession(ctx, store.AgentSession{TaskID: "task1", TmuxSession: "legato-task1", AgentKind: "claude-code", Status: "running", Activity: store.ActivityWorking}); err != nil {
		t.Fatal(err)
	}
	session, _ := db.GetAgentSessionByTaskID(ctx, "task1")
	if err := db.CreateExecution(ctx, store.Execution{ID: "ex-1", Kind: store.ExecutionInteractive, Status: store.ExecutionRunning, TaskID: "task1", ExecutionTaskID: "task1", AgentSessionID: &session.ID, StartedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetAgentHookState(ctx, session.ID, store.ActivityWorking, nil, store.HookSourcePlugin); err != nil {
		t.Fatal(err)
	}
	if err := db.RecordExecutionManagedHooks(ctx, store.ManagedHooksOwner{ExecutionID: "ex-1", TaskID: "task1"},
		[]store.ExecutionManagedHook{{Name: "codeeval", Events: []string{"stop"}, StopTimeout: 1}}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := db.PairPendingStop(ctx, store.PendingStop{ExecutionID: "ex-1", StopID: "stop-1", Side: store.PendingStopState, Deadline: time.Now().Add(-time.Second)}); err != nil {
		t.Fatal(err)
	}

	dataDir := t.TempDir()
	notifier := &countingNotifier{}
	var backstops []*managedHooksBackstop
	for range 2 {
		b := &managedHooksBackstop{dataDir: dataDir, db: db, push: notifier, every: 10 * time.Millisecond, retry: 10 * time.Millisecond}
		t.Cleanup(b.start())
		backstops = append(backstops, b)
	}
	deadline := time.Now().Add(10 * time.Second)
	for activityOf(t, db) != "" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if got := activityOf(t, db); got != "" {
		t.Fatalf("activity = %q, want idle after the backstop", got)
	}
	time.Sleep(100 * time.Millisecond) // a few more sweeps of both
	holders := 0
	for _, b := range backstops {
		if b.holding.Load() {
			holders++
		}
	}
	if holders != 1 {
		t.Fatalf("%d backstops hold the lock, want 1", holders)
	}
	if n := notifier.count(); n != 1 {
		t.Fatalf("notified %d times, want 1", n)
	}
	runs, err := db.ManagedHookRuns(ctx, "ex-1", 10)
	if err != nil || len(runs) != 1 || runs[0].Outcome != cli.ManagedHookUnreported {
		t.Fatalf("runs = %+v (%v), want one unreported", runs, err)
	}
}
