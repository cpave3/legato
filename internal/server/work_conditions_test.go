package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// conditionsServer serves the cards t1, t2 (declared to wait for t1), done
// and away.
func conditionsServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	ctx := context.Background()
	srv, db := reeveServer(t)
	for id, status := range map[string]string{"t1": "Doing", "t2": "Doing", "done": "Done", "away": "Doing"} {
		if err := db.CreateTask(ctx, store.Task{ID: id, Title: id, Status: status}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.InsertAwayTask(ctx, store.AwayTask{HandoffID: "h", TaskID: "away", WorkerInstanceID: "w", State: store.AwayAway, Purpose: "make_change", Kind: "new_branch", Repo: "o/r", Branch: "b", LeftColumn: "Doing"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.DeclareWorkCondition(ctx, store.WorkConditionRow{TaskID: "t2", Predicate: "closed", Target: "t1", Source: "agent", DeclaredBy: "ex-1", Reason: "its API"}, 20, nil); err != nil {
		t.Fatal(err)
	}
	srv.SetWorkItems(service.NewWorkEngine(db, service.WorkEngineOptions{}))
	return srv, db
}

// The operator declares what a card waits for and clears it, an agent's too,
// by its number or by what it waits for.
func TestTheOperatorDeclaresAndClearsConditions(t *testing.T) {
	t.Parallel()
	srv, db := conditionsServer(t)
	rec := callAs(srv, "secret", http.MethodPost, "/api/work-items/t1/conditions", `{"on": "merged:Acme/Widget#12", "reason": "its schema first"}`)
	var c service.DeclaredCondition
	if err := json.Unmarshal(rec.Body.Bytes(), &c); err != nil || rec.Code != http.StatusCreated {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if c.ID == 0 || c.TaskID != "t1" || c.Predicate != "merged" || c.Target != "acme/widget#12" || c.Source != "operator" || c.DeclaredBy != "operator" || c.Reason != "its schema first" {
		t.Errorf("declared %+v", c)
	}
	for _, path := range []string{fmt.Sprintf("/api/work-items/t1/conditions/%d", c.ID), "/api/work-items/t2/conditions?on=closed:t1"} {
		if rec := callAs(srv, "secret", http.MethodDelete, path, ""); rec.Code != http.StatusOK {
			t.Errorf("DELETE %s: %d %s", path, rec.Code, rec.Body)
		}
	}
	if rows, err := db.ListWorkConditions(context.Background(), nil); err != nil || len(rows) != 0 {
		t.Errorf("stand: %+v, %v", rows, err)
	}
}

func TestConditionsThatCannotBeDeclaredOrCleared(t *testing.T) {
	t.Parallel()
	srv, _ := conditionsServer(t)
	for _, tc := range []struct {
		method, path, body string
		status             int
		says               string
	}{
		{http.MethodPost, "/t1/conditions", `{"on": "tea:now", "reason": "x"}`, http.StatusBadRequest, "tea:now"},
		{http.MethodPost, "/t1/conditions", `{"on": "closed:t2"}`, http.StatusBadRequest, "reason"},
		{http.MethodPost, "/t1/conditions", `not json`, http.StatusBadRequest, "on"},
		{http.MethodPost, "/t1/conditions", `{"on": "closed:done", "reason": "x"}`, http.StatusConflict, "met already"},
		{http.MethodPost, "/t1/conditions", `{"on": "closed:t2", "reason": "x"}`, http.StatusConflict, "t2 waits for t1 to close"},
		{http.MethodPost, "/away/conditions", `{"on": "closed:t2", "reason": "x"}`, http.StatusConflict, "away"},
		{http.MethodPost, "/nope/conditions", `{"on": "closed:t2", "reason": "x"}`, http.StatusNotFound, "nope"},
		{http.MethodGet, "/t1/conditions", "", http.StatusMethodNotAllowed, ""},
		{http.MethodDelete, "/t1/conditions", "", http.StatusBadRequest, "on"},
		{http.MethodDelete, "/t1/conditions?on=closed:t2", "", http.StatusNotFound, "closed:t2"},
		{http.MethodDelete, "/t1/conditions/1", "", http.StatusNotFound, "1"},
		{http.MethodDelete, "/t1/conditions/one", "", http.StatusNotFound, "one"},
	} {
		rec := callAs(srv, "secret", tc.method, "/api/work-items"+tc.path, tc.body)
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.says) {
			t.Errorf("%s %s %s: %d %s, want %d saying %q", tc.method, tc.path, tc.body, rec.Code, rec.Body, tc.status, tc.says)
		}
	}
	without := New(nil, nil, nil, ":0")
	if status := serveJSON(t, without, http.MethodPost, "/api/work-items/t1/conditions", `{}`, nil); status != http.StatusServiceUnavailable {
		t.Errorf("without the engine: %d", status)
	}
}

// Both are changes, and the Reeve's own: its token makes them without an
// approval, and they are recorded as the Reeve's.
func TestConditionsAreTheReevesOwnChanges(t *testing.T) {
	t.Parallel()
	srv, db := conditionsServer(t)
	if rec := callAs(srv, "secret", http.MethodPost, "/api/reeve/sessions", `{}`); rec.Code != http.StatusCreated {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	session, err := db.CurrentReeveSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range [][2]string{{http.MethodPost, "/api/work-items/t1/conditions"}, {http.MethodDelete, "/api/work-items/t2/conditions/1"}, {http.MethodDelete, "/api/work-items/t2/conditions?on=closed:t1"}, {http.MethodPost, "/api/work-items/t1/nudge"}} {
		if info := ClassifyRequest(httptest.NewRequest(call[0], call[1], nil)); info.Class != ClassChange || !info.ReeveOwn() {
			t.Errorf("%v is %+v, want a change of the Reeve's own", call, info)
		}
	}
	rec := callAs(srv, session.APIToken, http.MethodPost, "/api/work-items/t1/conditions", `{"on": "merged:acme/widget#12", "reason": "x", "by": "operator", "source": "operator"}`)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"source":"reeve","declared_by":"`+session.TaskID+`"`) {
		t.Errorf("the Reeve's: %d %s", rec.Code, rec.Body)
	}
	if rec := callAs(srv, session.APIToken, http.MethodDelete, "/api/work-items/t1/conditions?on=merged:acme/widget%2312", ""); rec.Code != http.StatusOK {
		t.Errorf("clearing: %d %s", rec.Code, rec.Body)
	}
	// Everything else of a work item is the operator's.
	for _, call := range [][2]string{{http.MethodPost, "/api/work-items/t1/park"}, {http.MethodPost, "/api/work-items/t1/threads"}} {
		rec := callAs(srv, session.APIToken, call[0], call[1], `{}`)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "needs_approval") {
			t.Errorf("%v as the Reeve: %d %s", call, rec.Code, rec.Body)
		}
	}
}

// What is declared reaches the web UI once the item is worked out again.
func TestADeclaredConditionIsSentAsAChangeOfItsItem(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, db := conditionsServer(t)
	bus := events.New()
	srv := NewWithSwarm(nil, nil, nil, ":0", nil, bus, "")
	sent := make(chan WSMessage, 8)
	srv.hub.add(&wsClient{ctx: ctx, sendFn: func(m WSMessage) { sent <- m }})
	links := service.NewWorkLinks(db, nil)
	engine := service.NewWorkEngine(db, service.WorkEngineOptions{Bus: bus})
	links.After = engine.Linked
	links.SweepNow(ctx)
	srv.SetWorkItems(engine)
	srv.StartWorkItemEvents()
	links.Watch(ctx, bus, func() bool { return true })
	if status := serveJSON(t, srv, http.MethodPost, "/api/work-items/t1/conditions", `{"on": "merged:acme/widget#12", "reason": "x"}`, nil); status != http.StatusCreated {
		t.Fatalf("status %d", status)
	}
	for deadline := time.After(5 * time.Second); ; {
		select {
		case m := <-sent:
			if m.Type == MsgWorkItemsChanged && (m.Resync || strings.Contains(strings.Join(m.TaskIDs, " "), "t1")) {
				return
			}
		case <-deadline:
			t.Fatal("nothing was sent")
		}
	}
}
