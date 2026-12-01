package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// stalledServer serves conditionsServer's cards, t1 with an agent gone quiet,
// on a clock the test moves; told counts the nudges that reached it.
func stalledServer(t *testing.T) (srv *Server, db *store.Store, now *time.Time, told *int) {
	t.Helper()
	srv, db = conditionsServer(t)
	ctx := context.Background()
	if err := db.InsertAgentSession(ctx, store.AgentSession{TaskID: "t1", Slot: "main", TmuxSession: "legato-t1", AgentKind: "claude-code", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	session, err := db.GetAgentSessionByTaskID(ctx, "t1")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.CreateExecution(ctx, store.Execution{ID: "ex-1", TaskID: "t1", ExecutionTaskID: "t1", Kind: store.ExecutionInteractive, Status: "running", AgentKind: "claude-code", AgentSessionID: &session.ID, StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetAgentHookState(ctx, session.ID, store.ActivityWorking, nil, store.HookSourcePlugin); err != nil {
		t.Fatal(err)
	}
	at, count := time.Now().Add(time.Hour), 0
	engine := service.NewWorkEngine(db, service.WorkEngineOptions{Now: func() time.Time { return at }})
	engine.SetActors(service.WorkActors{service.WorkActMessage: func(context.Context, service.WorkActOn, string) error { count++; return nil }})
	srv.SetWorkItems(engine)
	links := service.NewWorkLinks(db, nil)
	links.After = engine.Linked
	links.SweepNow(ctx)
	return srv, db, &at, &count
}

// A stalled item is nudged once, by its card's ID; what is not stalled, is
// away, or does not exist is not.
func TestNudgeAWorkItem(t *testing.T) {
	srv, _, _, told := stalledServer(t)
	post := func(task string) int {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/work-items/%s/nudge", task), nil)
		req.SetPathValue("task_id", task)
		srv.workNudgeHandler()(rec, req)
		return rec.Code
	}
	for task, want := range map[string]int{"t2": http.StatusConflict, "away": http.StatusConflict, "none": http.StatusNotFound, "t1": http.StatusOK} {
		if got := post(task); got != want {
			t.Errorf("%s: %d, want %d", task, got, want)
		}
	}
	if got := post("t1"); got != http.StatusConflict || *told != 1 {
		t.Errorf("again: %d, told %d times; want 409 and once", got, *told)
	}
}

// The Reeve nudges a stall once with its own token, without an approval, and
// is refused a second with the reason; the operator is not.
func TestTheReeveNudgesAStallOnce(t *testing.T) {
	srv, db, now, told := stalledServer(t)
	if rec := callAs(srv, "secret", http.MethodPost, "/api/reeve/sessions", `{}`); rec.Code != http.StatusCreated {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	session, err := db.CurrentReeveSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	nudge := func(token string) *httptest.ResponseRecorder {
		return callAs(srv, token, http.MethodPost, "/api/work-items/t1/nudge", `{"by": "operator"}`)
	}
	if rec := nudge(session.APIToken); rec.Code != http.StatusOK || *told != 1 {
		t.Fatalf("the Reeve's: %d %s, told %d times", rec.Code, rec.Body, *told)
	}
	*now = now.Add(time.Hour)
	if rec := nudge(session.APIToken); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "the Reeve nudged this stall once already") || *told != 1 {
		t.Errorf("its second: %d %s, told %d times", rec.Code, rec.Body, *told)
	}
	if rec := nudge("secret"); rec.Code != http.StatusOK || *told != 2 {
		t.Errorf("the operator's: %d %s, told %d times", rec.Code, rec.Body, *told)
	}
}
