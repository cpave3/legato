package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// A stalled item is nudged once, by its card's ID; what is not stalled, is
// away, or does not exist is not.
func TestNudgeAWorkItem(t *testing.T) {
	srv, db := conditionsServer(t)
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
	now := time.Now().Add(time.Hour)
	engine := service.NewWorkEngine(db, service.WorkEngineOptions{Now: func() time.Time { return now }})
	told := 0
	engine.SetActors(service.WorkActors{service.WorkActMessage: func(context.Context, service.WorkActOn, string) error { told++; return nil }})
	srv.SetWorkItems(engine)
	links := service.NewWorkLinks(db, nil)
	links.After = engine.Linked
	links.SweepNow(ctx)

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
	if got := post("t1"); got != http.StatusConflict || told != 1 {
		t.Errorf("again: %d, told %d times; want 409 and once", got, told)
	}
}
