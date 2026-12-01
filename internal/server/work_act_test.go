package server

import (
	"context"
	"encoding/json"
	"errors"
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

// actServer serves t1 with a pull request that is ready to merge, and whose
// next read of GitHub finds found.
func actServer(t *testing.T, opts service.WorkEngineOptions) (srv *Server, db *store.Store, found func(change func(*service.PRStatus) error)) {
	t.Helper()
	ctx := context.Background()
	srv, db = conditionsServer(t)
	at := time.Now().Add(-time.Second)
	record := func(change func(*service.PRStatus) error) error {
		status := service.PRStatus{Repo: "acme/widget", Number: 7, State: "open", Head: "sha", Mergeable: "MERGEABLE", MergeState: "CLEAN", HeadBranch: "feat", BaseBranch: "main"}
		if err := change(&status); err != nil {
			return err
		}
		raw, err := json.Marshal(status)
		if err != nil {
			return err
		}
		at = at.Add(time.Millisecond)
		_, err = db.RecordPRStatus(ctx, store.PRStatusRow{Repo: status.Repo, Number: 7, State: status.State, Head: status.Head, Branch: status.HeadBranch, Status: string(raw), ReadAt: store.PRStatusTime(at)})
		return err
	}
	same := func(*service.PRStatus) error { return nil }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := db.TrackTaskBranches(ctx, "t1", []store.BranchRef{{Repo: "acme/widget", Branch: "feat"}}, service.BranchSourceAgent)
	must(err)
	must(db.SetTaskBranchPR(ctx, "t1", "acme/widget", "feat", &store.PRMeta{Repo: "acme/widget", Branch: "feat", PRNumber: 7, State: "OPEN"}))
	must(record(same))
	next := same
	opts.ReadPRAgain = time.Millisecond
	opts.ReadPR = func(context.Context, string, int) error { return record(next) }
	engine := service.NewWorkEngine(db, opts)
	srv.SetWorkItems(engine)
	links := service.NewWorkLinks(db, nil)
	links.After = engine.Linked
	links.SweepNow(ctx)
	return srv, db, func(change func(*service.PRStatus) error) { next = change }
}

const pressMerge = `{"decision": "merge:acme/widget#7", "revision": 1, "verb": "Merge #7", "target": "https://evil.example"}`

func pressed(srv *Server, token, body string) (int, struct {
	Error    string                `json:"error"`
	Item     service.WorkItem      `json:"item"`
	Decision *service.WorkDecision `json:"decision"`
}) {
	rec := callAs(srv, token, http.MethodPost, "/api/work-items/t1/act", body)
	var got struct {
		Error    string                `json:"error"`
		Item     service.WorkItem      `json:"item"`
		Decision *service.WorkDecision `json:"decision"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	return rec.Code, got
}

// A press is answered with the decision as it is, waiting, and every client
// that reads the items sees that; where it opens is the decision's alone.
func TestActOnADecision(t *testing.T) {
	t.Parallel()
	bus := events.New()
	srv, _, _ := actServer(t, service.WorkEngineOptions{Bus: bus})
	told := bus.Subscribe(events.EventWorkItemsChanged)
	code, got := pressed(srv, "secret", pressMerge)
	if code != http.StatusOK || got.Decision == nil || got.Decision.Waiting == nil || got.Decision.Target != "https://github.com/acme/widget/pull/7" {
		t.Fatalf("%d %+v", code, got)
	}
	select {
	case ev := <-told:
		if p := ev.Payload.(events.WorkItemsChangedPayload); len(p.TaskIDs) != 1 || p.TaskIDs[0] != "t1" {
			t.Errorf("told %+v", p)
		}
	case <-time.After(5 * time.Second):
		t.Error("nobody was told")
	}
	for _, path := range []string{"/api/work-items", "/api/work-items/t1"} {
		for range 2 {
			if rec := callAs(srv, "secret", http.MethodGet, path, ""); !strings.Contains(rec.Body.String(), "This row leaves when GitHub says #7 is merged.") {
				t.Errorf("%s: %s", path, rec.Body)
			}
		}
	}
	first := got.Decision.Waiting.ID
	if code, got = pressed(srv, "secret", strings.Replace(pressMerge, `"revision": 1`, `"revision": 999`, 1)); code != http.StatusOK || got.Decision.Waiting.ID == first {
		t.Errorf("again: %d %+v", code, got)
	}
	for _, id := range []int64{first, got.Decision.Waiting.ID} {
		if rec := callAs(srv, "secret", http.MethodDelete, fmt.Sprintf("/api/work-items/t1/act/%d", id), ""); rec.Code != http.StatusOK {
			t.Errorf("taken back: %d %s", rec.Code, rec.Body)
		}
	}
	if rec := callAs(srv, "secret", http.MethodGet, "/api/work-items/t1", ""); strings.Contains(rec.Body.String(), "This row leaves") {
		t.Error("it still waits")
	}
}

// A moved head is 409 with the new state; what cannot be read is refused, and
// says so.
func TestAnActThatIsRefused(t *testing.T) {
	t.Parallel()
	srv, db, found := actServer(t, service.WorkEngineOptions{})
	found(func(s *service.PRStatus) error {
		s.Head, s.Checks = "sha-2", []service.PRCheck{{Name: "go", State: service.CheckPending}}
		return nil
	})
	if code, got := pressed(srv, "secret", pressMerge); code != http.StatusConflict || got.Error != "#7 changed: checks running (go)" || got.Item.State != service.WorkBuilding || got.Item.TaskID != "t1" {
		t.Errorf("a moved head: %d %+v", code, got)
	}
	found(func(*service.PRStatus) error { return nil })
	if code, got := pressed(srv, "secret", pressMerge); code != http.StatusOK {
		t.Errorf("ready again: %d %+v", code, got)
	}
	found(func(*service.PRStatus) error { return errors.New("GitHub is away") })
	if code, got := pressed(srv, "secret", pressMerge); code != http.StatusBadGateway || !strings.Contains(got.Error, "GitHub is away") {
		t.Errorf("a source that fails: %d %+v", code, got)
	}
	for _, tc := range []struct {
		method, path, body string
		want               int
	}{
		{http.MethodPost, "/t1/act", `x`, http.StatusBadRequest}, {http.MethodPost, "/t1/act", `{}`, http.StatusBadRequest},
		{http.MethodPost, "/none/act", pressMerge, http.StatusNotFound}, {http.MethodPut, "/t1/act", pressMerge, http.StatusMethodNotAllowed},
		{http.MethodDelete, "/t1/act/x", ``, http.StatusBadRequest}, {http.MethodDelete, "/none/act/1", ``, http.StatusNotFound},
		{http.MethodPost, "/t1/act/1", ``, http.StatusMethodNotAllowed}, {http.MethodPost, "/t2/act", pressMerge, http.StatusConflict},
	} {
		if rec := callAs(srv, "secret", tc.method, "/api/work-items"+tc.path, tc.body); rec.Code != tc.want {
			t.Errorf("%s %s: %d %s, want %d", tc.method, tc.path, rec.Code, rec.Body, tc.want)
		}
	}
	without, _ := reeveServer(t)
	if rec := callAs(without, "secret", http.MethodPost, "/api/work-items/t1/act", pressMerge); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("without an engine: %d", rec.Code)
	}
	if acts, err := db.ListWorkActs(context.Background()); err != nil || len(acts) != 1 {
		t.Errorf("kept %+v, %v", acts, err)
	}
}

// The Reeve is refused, whatever is approved: an act is never part of a change
// set, and the service refuses it too.
func TestTheReeveNeverActs(t *testing.T) {
	t.Parallel()
	srv, db, _ := actServer(t, service.WorkEngineOptions{})
	if rec := callAs(srv, "secret", http.MethodPost, "/api/reeve/sessions", `{}`); rec.Code != http.StatusCreated {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	session, err := db.CurrentReeveSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"merge:acme/widget#7", "review:acme/widget#7", "plan:p@1", "brief:b"} {
		rec := callAs(srv, session.APIToken, http.MethodPost, "/api/work-items/t1/act", `{"decision": "`+kind+`"}`)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "never") {
			t.Errorf("%s: %d %s", kind, rec.Code, rec.Body)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/work-items/t1/act", strings.NewReader(`{"decision": "`+kind+`"}`))
		req.SetPathValue("task_id", "t1")
		rec = httptest.NewRecorder()
		srv.workActHandler()(rec, req.WithContext(context.WithValue(req.Context(), reeveKey{}, service.ReeveIdentity{TaskID: "reeve-1"})))
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s, past the route: %d %s", kind, rec.Code, rec.Body)
		}
	}
	for _, call := range [][2]string{{http.MethodPost, "/api/work-items/t1/act"}, {http.MethodDelete, "/api/work-items/t1/act/1"}} {
		if info := ClassifyRequest(httptest.NewRequest(call[0], call[1], nil)); info.Class != ClassNever {
			t.Errorf("%v is %+v", call, info)
		}
	}
}
