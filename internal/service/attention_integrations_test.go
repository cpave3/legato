package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

func TestIntegrationProblemsReachAttention(t *testing.T) {
	t.Parallel()
	db := newIntegrationStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	_ = db.InsertDelegation(ctx, store.Delegation{ID: "dl-1", Integration: "argus", IdempotencyKey: "k1", RequestHash: "h", CaseID: "ci:a/b#1", Mode: "fix", Target: "{}", Brief: "b", TaskID: "t1", Route: "start", State: store.DelegationPending})
	_ = db.SetDelegationFailed(ctx, "dl-1", "spawn_failed", "tmux is gone")
	_ = db.InsertDelegation(ctx, store.Delegation{ID: "dl-2", Integration: "argus", IdempotencyKey: "k2", RequestHash: "h", CaseID: "ci:a/b#2", Mode: "fix", Target: "{}", Brief: "b", TaskID: "t1", Route: "message", State: store.DelegationPending})
	_ = db.SetDelegationFailed(ctx, "dl-2", "denied", "the person refused this delegation")
	_ = db.InsertCaseReply(ctx, store.CaseReply{ID: "cr-1", DelegationID: "dl-3", CaseID: "ci:a/b#3", TaskID: "t2", Body: "{}", CreatedAt: now, NextAttemptAt: now})
	_ = db.MarkCaseReplyFailed(ctx, "cr-1", "not taken by Argus within 24 hours")
	_ = db.SaveIntegration(ctx, store.Integration{Name: "argus", URL: "https://argus.lan", TokenEndpoint: "https://argus.lan/token", ClientID: "c"})
	_ = db.SetIntegrationState(ctx, "argus", store.IntegrationDisconnected)

	items, err := NewIntegrationAttentionAdapter(db).Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]AttentionInput{}
	for _, item := range items {
		got[item.SignalKind+" "+item.SourceKey] = item
	}
	if len(items) != 3 {
		t.Fatalf("items = %+v", items)
	}
	if d := got[AttentionSignalDelegationFailed+" dl-1"]; d.TaskID != "t1" || d.Navigation.Kind != "task" {
		t.Fatalf("delegation item = %+v", d)
	}
	if r := got[AttentionSignalCaseReplyFailed+" cr-1"]; r.TaskID != "t2" {
		t.Fatalf("reply item = %+v", r)
	}
	if c := got[AttentionSignalIntegrationDisconnected+" argus"]; c.Urgency != "high" {
		t.Fatalf("connection item = %+v", c)
	}
	for _, signal := range []string{AttentionSignalDelegationFailed, AttentionSignalCaseReplyFailed, AttentionSignalIntegrationDisconnected} {
		if !knownAttentionSignals[signal] {
			t.Errorf("%s is not allowed", signal)
		}
	}
}

func TestALostBurnliteConnectionReachesAttention(t *testing.T) {
	t.Parallel()
	f := newBurnliteLinkFixture(t, nil)
	ctx := context.Background()
	f.connectBoard(t)
	items, _ := NewIntegrationAttentionAdapter(f.db).Snapshot(ctx)
	if len(items) != 0 {
		t.Fatalf("a connected Burnlite raised %+v", items)
	}
	// Burnlite refuses the shared refresh token: the board and agents both
	// lost it, and the operator must connect again.
	f.provider.mu.Lock()
	f.provider.refuseAll = true
	f.provider.mu.Unlock()
	f.clock.Add(2 * time.Hour)
	if _, err := f.links.Tokens().Token(ctx, false); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("token after refusal: %v", err)
	}
	items, err := NewIntegrationAttentionAdapter(f.db).Snapshot(ctx)
	if err != nil || len(items) != 1 {
		t.Fatalf("items = %+v, %v", items, err)
	}
	item := items[0]
	if item.SignalKind != AttentionSignalIntegrationDisconnected || item.SourceKey != "burnlite" || item.Urgency != "high" ||
		item.Navigation.Target != "integrations" || item.Title != "Legato lost its connection to Burnlite" {
		t.Fatalf("item = %+v", item)
	}
	// The operator disconnecting is not news to them.
	if _, err := f.settings.Disconnect(ctx); err != nil {
		t.Fatal(err)
	}
	if items, _ := NewIntegrationAttentionAdapter(f.db).Snapshot(ctx); len(items) != 0 {
		t.Fatalf("a disconnect raised %+v", items)
	}
}

// A Burnlite connection granted no write:tasks is raised until a connect
// grants it; nothing is raised while connected with write access.
func TestAReadOnlyBurnliteConnectionIsRaisedUntilWriteIsGranted(t *testing.T) {
	f := newBurnliteLinkFixture(t, nil)
	ctx := context.Background()
	adapter := NewBurnliteAccessAttentionAdapter(f.links.Status)
	if items, err := adapter.Snapshot(ctx); err != nil || len(items) != 0 {
		t.Fatalf("not connected: %+v, %v", items, err)
	}
	f.provider.grantScope = "read:tasks"
	f.connectBoard(t)
	items, err := adapter.Snapshot(ctx)
	if err != nil || len(items) != 1 {
		t.Fatalf("read only: %+v, %v", items, err)
	}
	item := items[0]
	if item.SignalKind != AttentionSignalIntegrationReadOnly || item.SourceKey != "burnlite" || item.Navigation.Target != "burnlite" ||
		!strings.Contains(item.Title, "connect again to let workflows write tickets") {
		t.Fatalf("item = %+v", item)
	}
	if err := validateAttentionInput(AttentionInput{Producer: adapter.Producer(), SignalKind: item.SignalKind, SourceKey: item.SourceKey, SourceRevision: item.SourceRevision,
		Title: item.Title, Reason: item.Reason, Category: item.Category, Urgency: item.Urgency, Navigation: item.Navigation, Actions: item.Actions}); err != nil {
		t.Fatal(err)
	}
	f.provider.mu.Lock()
	f.provider.grantScope = BurnliteScope
	f.provider.mu.Unlock()
	f.connectBoard(t)
	if items, err := adapter.Snapshot(ctx); err != nil || len(items) != 0 {
		t.Fatalf("after a full grant: %+v, %v", items, err)
	}
}
