package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

// workItemsServer serves a board with a card done today and one in Doing
// with nothing running.
func workItemsServer(t *testing.T) (*Server, *service.WorkEngine) {
	t.Helper()
	ctx := context.Background()
	db := storetest.New(t)
	now := time.Now()
	for id, status := range map[string]string{"done": "Done", "parked": "Doing"} {
		at := now.UTC().Format(time.RFC3339)
		if err := db.CreateTask(ctx, store.Task{ID: id, Title: "Card " + id, Status: status, CreatedAt: at, UpdatedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	links := service.NewWorkLinks(db, nil)
	engine := service.NewWorkEngine(db, service.WorkEngineOptions{
		Now: func() time.Time { return now }, Untied: links.Untied, Load: service.NewAgentLoadService(service.AgentLoadOptions{Store: db}).Load,
	})
	links.After = engine.Linked
	links.SweepNow(ctx)
	srv := New(nil, nil, nil, ":0")
	srv.SetWorkItems(engine)
	return srv, engine
}

func TestWorkItemsAreServedByLane(t *testing.T) {
	t.Parallel()
	srv, engine := workItemsServer(t)
	var body map[string]json.RawMessage
	if status := serveJSON(t, srv, http.MethodGet, "/api/work-items", "", &body); status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	if got, want := string(body["lanes"]), `{"blocked":0,"done":1,"moving":0,"needs_you":0,"stalled":0}`; got != want {
		t.Errorf("lanes %s, want %s", got, want)
	}
	if string(body["parked"]) != "1" || string(body["untied"]) != "[]" || string(body["revision"]) != "1" {
		t.Errorf("parked %s, untied %s, revision %s", body["parked"], body["untied"], body["revision"])
	}
	var asOf time.Time
	if err := json.Unmarshal(body["as_of"], &asOf); err != nil || !asOf.Equal(engine.AsOf()) {
		t.Errorf("as of %s, %v", body["as_of"], err)
	}
	var load map[string]json.RawMessage
	if err := json.Unmarshal(body["load"], &load); err != nil || load["working"] == nil || load["starts"] == nil {
		t.Errorf("load %s, %v", body["load"], err)
	}
	var items []map[string]any
	if err := json.Unmarshal(body["items"], &items); err != nil || len(items) != 1 {
		t.Fatalf("items %s, %v", body["items"], err)
	}
	for name, want := range map[string]any{"task_id": "done", "key": "done", "title": "Card done", "column": "Done", "state": "done", "lane": "done", "rule": "done_column", "revision": 1.0} {
		if items[0][name] != want {
			t.Errorf("%s = %v, want %v", name, items[0][name], want)
		}
	}
}

// ?lane= keeps the items of one lane; the counts stay of all.
func TestWorkItemsOfOneLane(t *testing.T) {
	t.Parallel()
	srv, _ := workItemsServer(t)
	for lane, want := range map[string]int{"": 1, "done": 1, "needs": 0, "needs_you": 0} {
		var view service.WorkView
		if status := serveJSON(t, srv, http.MethodGet, "/api/work-items?lane="+lane, "", &view); status != http.StatusOK || len(view.Items) != want || view.Items == nil || view.Lanes["done"] != 1 {
			t.Errorf("%q: %d, %d items, lanes %v", lane, status, len(view.Items), view.Lanes)
		}
	}
	if status := serveJSON(t, srv, http.MethodGet, "/api/work-items?lane=queued", "", nil); status != http.StatusBadRequest {
		t.Errorf("a lane there is not: %d", status)
	}
}

func TestOneWorkItemIsServedWithItsFacts(t *testing.T) {
	t.Parallel()
	srv, _ := workItemsServer(t)
	var body struct {
		TaskID  string                  `json:"task_id"`
		State   string                  `json:"state"`
		Rule    string                  `json:"rule"`
		Facts   *service.WorkFacts      `json:"facts"`
		Sources []service.WorkSource    `json:"sources"`
		History []store.WorkStateChange `json:"history"`
	}
	if status := serveJSON(t, srv, http.MethodGet, "/api/work-items/parked", "", &body); status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	if body.TaskID != "parked" || body.State != "parked" || body.Rule != "nothing_live" || body.Facts == nil || body.Facts.Card.Column != "Doing" || len(body.Sources) != 2 || len(body.History) != 1 {
		t.Errorf("item %+v", body)
	}
	if status := serveJSON(t, srv, http.MethodGet, "/api/work-items/nobody", "", nil); status != http.StatusNotFound {
		t.Errorf("no item: status %d, want 404", status)
	}
}

func TestDisagreementsAreListed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := storetest.New(t)
	at := time.Date(2026, 11, 30, 6, 0, 0, 0, time.UTC)
	for i, surface := range []string{"card", "attention"} {
		if err := db.ApplyWorkDisagreements(ctx, []int64{int64(i)}, []store.WorkDisagreement{{TaskID: "c-1", Surface: surface, ItemSays: "needs_decision", SurfaceSays: "nothing", Rule: "plan", Revision: 7, At: "2026-11-30T05:00:00Z"}}, at); err != nil {
			t.Fatal(err)
		}
	}
	srv := New(nil, nil, nil, ":0")
	srv.SetWorkItems(service.NewWorkEngine(db, service.WorkEngineOptions{}))
	const open = `{"id":2,"task_id":"c-1","surface":"attention","item_says":"needs_decision","surface_says":"nothing","rule":"plan","revision":7,"at":"2026-11-30T05:00:00Z"}`
	const resolved = `{"id":1,"task_id":"c-1","surface":"card","item_says":"needs_decision","surface_says":"nothing","rule":"plan","revision":7,"at":"2026-11-30T05:00:00Z","resolved_at":"2026-11-30T06:00:00Z"}`
	for path, want := range map[string]string{
		"/api/work-items/disagreements":           `{"disagreements":[` + open + `,` + resolved + `]}`,
		"/api/work-items/disagreements?open=true": `{"disagreements":[` + open + `]}`,
	} {
		var body json.RawMessage
		if status := serveJSON(t, srv, http.MethodGet, path, "", &body); status != http.StatusOK || string(body) != want {
			t.Errorf("%s: %d %s\nwant %s", path, status, body, want)
		}
	}
}

type failingWorkItems struct{ *service.WorkEngine }

func (failingWorkItems) View(context.Context) (service.WorkView, error) {
	return service.WorkView{}, errors.New("the database is locked")
}

func TestWorkItemsAreRead(t *testing.T) {
	t.Parallel()
	srv := New(nil, nil, nil, ":0")
	for _, path := range []string{"/api/work-items", "/api/work-items/card", "/api/work-items/disagreements"} {
		if status := serveJSON(t, srv, http.MethodGet, path, "", nil); status != http.StatusServiceUnavailable {
			t.Errorf("%s without the engine: status %d, want 503", path, status)
		}
		if status := serveJSON(t, srv, http.MethodPost, path, "{}", nil); status != http.StatusMethodNotAllowed {
			t.Errorf("a POST of %s: status %d, want 405", path, status)
		}
		if info := ClassifyRequest(httptest.NewRequest(http.MethodGet, path, nil)); info.Class != ClassRead || !info.Known {
			t.Errorf("%s is %+v, want a read", path, info)
		}
	}
	srv.SetWorkItems(failingWorkItems{})
	if status := serveJSON(t, srv, http.MethodGet, "/api/work-items", "", nil); status != http.StatusInternalServerError {
		t.Errorf("a failed read: status %d, want 500", status)
	}
}

// Every write of the engine, this process's or another's, is sent to the web
// UI; a sweep that found nothing is not.
func TestWorkItemsChangedIsSent(t *testing.T) {
	t.Parallel()
	bus := events.New()
	srv := NewWithSwarm(nil, nil, nil, ":0", nil, bus, "")
	sent := make(chan WSMessage, 4)
	srv.hub.add(&wsClient{ctx: context.Background(), sendFn: func(m WSMessage) { sent <- m }})
	srv.StartWorkItemEvents()
	publish := func(p events.WorkItemsChangedPayload) {
		bus.Publish(events.Event{Type: events.EventWorkItemsChanged, Payload: p})
	}
	publish(events.WorkItemsChangedPayload{Revision: 6, Sweep: true})
	publish(events.WorkItemsChangedPayload{TaskIDs: []string{"a", "b"}, Revision: 7})
	select {
	case m := <-sent:
		if m.Type != "work_items_changed" || m.Revision != 7 || !slices.Equal(m.TaskIDs, []string{"a", "b"}) {
			t.Errorf("sent %+v", m)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("nothing was sent")
	}
	// Too many to name: any may have changed.
	publish(events.WorkItemsChangedPayload{Revision: 8, Resync: true})
	select {
	case m := <-sent:
		if m.Type != "work_items_changed" || m.Revision != 8 || len(m.TaskIDs) != 0 || !m.Resync {
			t.Errorf("sent %+v, want a resync", m)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a resync was not sent")
	}
}
