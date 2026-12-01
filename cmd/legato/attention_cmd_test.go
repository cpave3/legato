package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/server"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

// decidedWork is a store whose card has a plan to decide on, as the engine of
// the Legato that computes left it.
func decidedWork(t *testing.T) *store.Store {
	t.Helper()
	db := storetest.New(t)
	ctx := context.Background()
	if err := db.CreateTask(ctx, store.Task{ID: "card", Title: "Ship it", Status: "Doing"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB().Exec(`INSERT INTO plans (id, task_id, title, status) VALUES ('pl-1', 'card', 'The plan', 'proposed')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB().Exec(`INSERT INTO attention_items (id, producer, source_key, source_revision, title, reason, category, urgency, signal_kind, navigation_json, actions_json, status)
		VALUES ('att-old', 'plans', 'pl-1', '1', 'The plan', 'Decide', 'approval', 'normal', 'plan_decision', '{}', '[]', 'open')`); err != nil {
		t.Fatal(err)
	}
	// Its agent runs: a card with nothing live is parked.
	if err := db.InsertAgentSession(ctx, store.AgentSession{TaskID: "card", Slot: "main", TmuxSession: "legato-card", AgentKind: "claude-code", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	session, err := db.GetAgentSessionByTaskID(ctx, "card")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.CreateExecution(ctx, store.Execution{ID: "ex-1", Kind: store.ExecutionInteractive, Status: store.ExecutionRunning, TaskID: "card", ExecutionTaskID: "card", AgentSessionID: &session.ID, StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	engine := service.NewWorkEngine(db, service.WorkEngineOptions{})
	links := service.NewWorkLinks(db, nil)
	links.After = engine.Linked
	links.SweepNow(ctx)
	return db
}

// With no Legato running, the list is what the database says: the work as it
// was kept, last known, and nothing of a retired producer.
func TestAttentionListReadsTheWorkFromTheDatabase(t *testing.T) {
	ctx := context.Background()
	t.Setenv("LEGATO_TASK_ID", "")
	db := decidedWork(t)
	cfg := &config.Config{DataDir: t.TempDir()}
	items, err := attentionItems(ctx, cfg, db, service.AttentionFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].SourceKey != "plan:pl-1" || items[0].Decision == nil || !items[0].Decision.LastKnown || items[0].TaskKey != "card" {
		t.Fatalf("items %+v", items)
	}
	if none, err := attentionItems(ctx, cfg, db, service.AttentionFilter{Producer: "approvals"}); err != nil || len(none) != 0 {
		t.Errorf("filtered: %+v, %v", none, err)
	}
}

// With one running, it is that Legato's own list, in its order and as sure.
func TestAttentionListIsTheRunningLegatos(t *testing.T) {
	t.Parallel()
	db := decidedWork(t)
	srv := server.New(nil, nil, nil, "")
	engine := service.NewWorkEngine(db, service.WorkEngineOptions{})
	if err := engine.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	rt := &approvalRuntime{work: engine}
	attention := service.NewAttentionService(db, events.New())
	rt.registerWorkAttention(attention, db)
	if err := attention.Retire(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := attention.ReconcileAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	srv.SetAttentionService(attention)
	var asked string
	get := func(_ context.Context, method, path string, _ []byte) (int, string, error) {
		asked = path
		response := httptest.NewRecorder()
		srv.Handler().ServeHTTP(response, httptest.NewRequest(method, path, nil))
		return response.Code, response.Body.String(), nil
	}
	items, ok := servedAttention(context.Background(), get, service.AttentionFilter{Producer: "work"})
	if !ok || len(items) != 1 || items[0].Rank != 1 || items[0].Decision == nil || items[0].Decision.LastKnown || !strings.Contains(asked, "producer=work") {
		t.Fatalf("served %v %+v by %s", ok, items, asked)
	}
	for _, answer := range []struct {
		code int
		body string
	}{{http.StatusUnauthorized, "{}"}, {http.StatusOK, "no json"}} {
		if items, ok := servedAttention(context.Background(), func(context.Context, string, string, []byte) (int, string, error) {
			return answer.code, answer.body, nil
		}, service.AttentionFilter{}); ok {
			t.Errorf("%+v is a list: %+v", answer, items)
		}
	}
}
