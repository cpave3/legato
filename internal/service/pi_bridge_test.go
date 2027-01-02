package service

import (
	"context"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/pibridge"
	"github.com/cpave3/legato/internal/engine/store"
)

func TestDiscoverRebindsAPiAgentToItsBridge(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	svc, s, publisher := newDiscoveryTestService(t)
	runningAgent(t, s, "TASK-PI", "pi")

	remote := "http://192.0.2.1:9/secret"
	if err := pibridge.WriteLockfile(ipc.SocketDir(), "TASK-PI", pibridge.Lockfile{SessionID: "TASK-PI", URL: remote}); err != nil {
		t.Fatal(err)
	}
	if err := svc.DiscoverChimera(context.Background(), "TASK-PI"); err != ErrChimeraDiscoveryNotFound {
		t.Fatalf("a bridge off loopback: %v", err)
	}

	endpoint := nativeEndpoint(t, "TASK-PI", "TASK-PI")
	if err := pibridge.WriteLockfile(ipc.SocketDir(), "TASK-PI", pibridge.Lockfile{SessionID: "TASK-PI", URL: endpoint}); err != nil {
		t.Fatal(err)
	}
	if err := svc.DiscoverChimera(context.Background(), "TASK-PI"); err != nil {
		t.Fatal(err)
	}
	if sessionID, bound := binding(t, s, "TASK-PI"); sessionID != "TASK-PI" || bound != endpoint {
		t.Fatalf("binding = %q / %q", sessionID, bound)
	}
	if len(publisher.discoveries) != 1 {
		t.Fatalf("discoveries = %v", publisher.discoveries)
	}
}

func TestPiSupportsResumeAndFocusCompaction(t *testing.T) {
	t.Parallel()
	if !SupportsTaskResume("pi") {
		t.Fatal("SupportsTaskResume(pi) = false, want true")
	}
	if !CanCompact("pi") {
		t.Fatal("CanCompact(pi) = false, want true")
	}
	if !compactTools["pi"].takesFocus {
		t.Fatal("pi compaction should accept focus instructions")
	}
	if agentForeground("pi", "pi") {
		t.Fatal("agentForeground(pi) must be false so messages never fall back to tmux send-keys")
	}
}

func TestRecordPiUsageStoresToolAsPi(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newServiceTestStore(t)
	now := time.Now().UTC().Truncate(time.Second)
	if err := s.CreateTask(ctx, store.Task{ID: "task-pi-usage", Title: "Pi usage", Status: "todo"}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateExecution(ctx, store.Execution{
		ID:              "ex-pi-1",
		TaskID:          "task-pi-usage",
		ExecutionTaskID: "task-pi-usage",
		Kind:            store.ExecutionInteractive,
		AgentKind:       "pi",
		Status:          store.ExecutionRunning,
		StartedAt:       now.Add(-time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	err := RecordChimeraUsage(ctx, s, "ex-pi-1", []ChimeraUsage{{
		RequestID:         "req-1",
		At:                now,
		Model:             "citron/Muse Glimmer 1.5 30B INT4 (Q4_K)",
		InputTokens:       200,
		OutputTokens:      50,
		CachedInputTokens: 20,
	}}, now)
	if err != nil {
		t.Fatalf("RecordChimeraUsage(pi): %v", err)
	}
	events, err := s.QueryUsage(ctx, now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Tool != "pi" || events[0].InputTokens != 180 || events[0].CacheReadTokens != 20 || events[0].OutputTokens != 50 {
		t.Fatalf("events = %+v", events)
	}
}
