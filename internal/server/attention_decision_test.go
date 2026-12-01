package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// A decision taken through Attention's endpoint is gone from Mission Control,
// and one taken through Mission Control's is gone from Attention: one record.
func TestActingThroughEitherEndpointClearsBoth(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	srv, db, found := actServer(t, service.WorkEngineOptions{})
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	work := srv.workItems.(*service.WorkEngine)
	approvals := service.NewApprovalService(db, service.ApprovalServiceOptions{})
	approvals.RegisterResolver("test", &approvalsResolver{})
	srv.SetApprovalService(approvals)
	attention := service.NewAttentionService(db, nil)
	attention.SetWork(work)
	adapter := service.NewApprovalAttentionAdapter(approvals)
	ok(attention.RegisterProducer(service.NewWorkAttentionAdapter(work, db)))
	ok(attention.RegisterProducer(adapter))
	ok(attention.RegisterHandler(adapter.Producer(), adapter))
	srv.SetAttentionService(attention)
	for _, card := range []string{"in-attention", "in-mission"} {
		ok(db.CreateTask(ctx, store.Task{ID: card, Title: card, Status: "Doing"}))
		_, _, err := approvals.Submit(ctx, service.ApprovalInput{Source: "test", SourceKey: card + "/1", TaskID: card, Title: "Push " + card, Blocking: true,
			Options: []service.ApprovalOption{{ID: "once", Label: "Allow", Kind: service.ApprovalAllow}}})
		ok(err)
	}
	links := service.NewWorkLinks(db, nil)
	links.After = work.Linked
	type entry struct{ id, key, revision string }
	lists := func() (stream map[string]entry, mission []string) {
		t.Helper()
		links.SweepNow(ctx)
		ok(attention.ReconcileAll(ctx))
		var rail struct {
			Items []service.AttentionItem `json:"items"`
		}
		ok(json.Unmarshal(callAs(srv, "secret", http.MethodGet, "/api/attention?view=rail", "").Body.Bytes(), &rail))
		stream = map[string]entry{}
		for _, item := range rail.Items {
			stream[item.Work.TaskID] = entry{item.ID, item.SourceKey, item.SourceRevision}
		}
		var view service.WorkView
		ok(json.Unmarshal(callAs(srv, "secret", http.MethodGet, "/api/work-items", "").Body.Bytes(), &view))
		return stream, view.NeedsYou.Items
	}
	both := func(want ...string) map[string]entry {
		t.Helper()
		stream, mission := lists()
		slices.Sort(mission)
		var cards []string
		for card := range stream {
			cards = append(cards, card)
		}
		slices.Sort(cards)
		if !slices.Equal(cards, want) || !slices.Equal(mission, want) {
			t.Fatalf("Attention has %q, Mission Control %q, want %q", cards, mission, want)
		}
		return stream
	}
	stream := both("in-attention", "in-mission", "t1")

	of := stream["in-attention"]
	if rec := callAs(srv, "secret", http.MethodPost, "/api/attention/"+of.id+"/actions/allow:once", fmt.Sprintf(`{"expected_revision":%q}`, of.revision)); rec.Code != http.StatusNoContent {
		t.Fatalf("Attention's action: %d %s", rec.Code, rec.Body)
	}
	both("in-mission", "t1")

	// Mission Control answers an approval at the approval's own endpoint, with
	// the request its decision names.
	item, err := work.Get(ctx, "in-mission")
	ok(err)
	if rec := callAs(srv, "secret", http.MethodPost, "/api/approvals/"+item.Decision.On.ID+"/decision", `{"decision":"allow","option":"once"}`); rec.Code != http.StatusOK {
		t.Fatalf("Mission Control's answer: %d %s", rec.Code, rec.Body)
	}
	both("t1")

	// A press that waits is on both, and goes from both as the truth changes.
	if code, _ := pressed(srv, "secret", pressMerge); code != http.StatusOK {
		t.Fatalf("pressed: %d", code)
	}
	both("t1")
	found(func(s *service.PRStatus) error { s.State = "merged"; return nil })
	if code, _ := pressed(srv, "secret", pressMerge); code != http.StatusConflict {
		t.Fatalf("pressed once it merged: %d", code)
	}
	both()
}
