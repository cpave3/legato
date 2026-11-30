package service

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// LEG-720: an agent whose SSH agent socket could not be served again after
// a restart is an Attention item naming it and saying to reload it, until
// the socket is served or the agent ends.
func TestAnSSHSocketThatCannotBeServedAgainIsAnAttentionItem(t *testing.T) {
	t.Parallel()
	s, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	for _, id := range []string{"ex-1", "ex-2"} {
		if err := s.CreateExecution(ctx, store.Execution{ID: id, Kind: store.ExecutionInteractive, Status: store.ExecutionRunning, TaskID: "task-" + id, ExecutionTaskID: "task-" + id, TaskTitle: "Fix the login", StartedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	if changed, err := s.SetExecutionSSHSocketProblem(ctx, "ex-1", "it was started before Legato kept each socket in a folder"); err != nil || !changed {
		t.Fatalf("changed %v, %v", changed, err)
	}
	if changed, _ := s.SetExecutionSSHSocketProblem(ctx, "ex-1", "it was started before Legato kept each socket in a folder"); changed {
		t.Fatal("the same problem again counted as a change")
	}
	adapter := NewCredentialSocketAttentionAdapter(s)
	items, err := adapter.Snapshot(ctx)
	if err != nil || len(items) != 1 {
		t.Fatalf("items = %+v %v", items, err)
	}
	item := items[0]
	if item.SignalKind != AttentionSignalSSHAgentUnserved || item.TaskID != "task-ex-1" || item.Navigation.Kind != "agent" || item.Navigation.Target != "task-ex-1" || item.Urgency != "high" {
		t.Fatalf("item = %+v", item)
	}
	if !strings.Contains(item.Title, "Fix the login") || !strings.Contains(item.Title, "Reload") || !strings.Contains(item.Detail, "folder") {
		t.Fatalf("item words = %q / %q / %q", item.Title, item.Reason, item.Detail)
	}
	if !knownAttentionSignals[item.SignalKind] {
		t.Fatal("the signal is not known to the attention registry")
	}

	// Served again: the item goes.
	if _, err := s.SetExecutionSSHSocketProblem(ctx, "ex-1", ""); err != nil {
		t.Fatal(err)
	}
	if items, _ := adapter.Snapshot(ctx); len(items) != 0 {
		t.Fatalf("items once served = %+v", items)
	}
	// An ended agent has no item.
	_, _ = s.SetExecutionSSHSocketProblem(ctx, "ex-2", "listen: address in use")
	_ = s.TerminalizeExecution(ctx, "ex-2", store.ExecutionSucceeded)
	if items, _ := adapter.Snapshot(ctx); len(items) != 0 {
		t.Fatalf("items of an ended agent = %+v", items)
	}
}
