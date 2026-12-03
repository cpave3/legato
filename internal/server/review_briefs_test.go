package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

func TestAReviewBriefIsReadAndItsItemsAcknowledgedThroughTheAPI(t *testing.T) {
	srv, db, _, _ := newDocumentImageServer(t)
	bus := events.New()
	changes := bus.Subscribe(events.EventWorkflowChanged)
	srv.SetReviewService(service.NewReviewService(db, nil, bus))
	ctx := context.Background()
	brief, err := db.InsertReviewBrief(ctx, store.ReviewBrief{LoopID: "rl-1", RunID: "wr-1", AttemptID: "a-1", HostTask: "task1", TaskID: "task1", State: store.ReviewBriefBriefing})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceReviewBriefItems(ctx, brief.ID, []store.ReviewBriefItem{{ID: "bi-1", Key: "k", Kind: service.BriefKindDecision, Severity: "high", Title: "Closed loops", Change: "new"}}, false, ""); err != nil {
		t.Fatal(err)
	}

	read := agentUIRequest(srv, http.MethodGet, "/api/review-briefs/"+brief.ID)
	var view service.ReviewBriefView
	if read.Code != http.StatusOK || json.Unmarshal(read.Body.Bytes(), &view) != nil || view.Count != 1 || view.Items[0].KindLabel != "Decision made for you" {
		t.Fatalf("read %d: %s", read.Code, read.Body.String())
	}

	post := func(item, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/review-briefs/"+brief.ID+"/items/"+item+"/outcome", strings.NewReader(body)))
		return rec
	}
	if got := post("bi-1", `{"outcome":"shrugged"}`); got.Code != http.StatusBadRequest {
		t.Fatalf("an unknown outcome: %d %s", got.Code, got.Body.String())
	}
	if got := post("bi-9", `{"outcome":"acknowledged"}`); got.Code != http.StatusNotFound {
		t.Fatalf("an unknown item: %d %s", got.Code, got.Body.String())
	}
	got := post("bi-1", `{"outcome":"acknowledged","note":"fine by me"}`)
	if got.Code != http.StatusOK || json.Unmarshal(got.Body.Bytes(), &view) != nil || view.Items[0].Outcome != service.BriefAcknowledged || view.Items[0].OutcomeNote != "fine by me" {
		t.Fatalf("acknowledge %d: %s", got.Code, got.Body.String())
	}
	select {
	case event := <-changes:
		if payload, _ := event.Payload.(events.WorkflowChangedPayload); payload.RunID != "wr-1" {
			t.Fatalf("published %+v", event)
		}
	default:
		t.Fatal("an outcome published no workflow change, so a gate waiting on the brief would wait for the timer")
	}
	// An empty outcome opens the acknowledged item again (Undo, Change).
	got = post("bi-1", `{"outcome":""}`)
	var reopened service.ReviewBriefView
	if got.Code != http.StatusOK || json.Unmarshal(got.Body.Bytes(), &reopened) != nil || reopened.Items[0].Outcome != "" || reopened.Items[0].OutcomeNote != "" {
		t.Fatalf("reopen %d: %s", got.Code, got.Body.String())
	}
	if got := post("bi-1", `{"outcome":""}`); got.Code != http.StatusBadRequest {
		t.Fatalf("reopening an open item: %d %s", got.Code, got.Body.String())
	}
	if missing := agentUIRequest(srv, http.MethodGet, "/api/review-briefs/rb-none"); missing.Code != http.StatusNotFound {
		t.Fatalf("a missing brief: %d", missing.Code)
	}
}

type recordingBriefPoster struct{ posted []string }

func (p *recordingBriefPoster) PostBrief(_ context.Context, briefID string) ([]store.ReviewBriefPost, error) {
	p.posted = append(p.posted, briefID)
	return []store.ReviewBriefPost{{PR: 12, CommentID: 7, PostedAt: "2026-11-29T00:00:00Z"}}, nil
}

func TestAReviewBriefIsExportedCountedAndPostedThroughTheAPI(t *testing.T) {
	srv, db, _, _ := newDocumentImageServer(t)
	ctx := context.Background()
	brief, _ := db.InsertReviewBrief(ctx, store.ReviewBrief{LoopID: "rl-1", RunID: "wr-1", AttemptID: "a-1", HostTask: "task1", TaskID: "task1", State: store.ReviewBriefBriefing})
	_ = db.ReplaceReviewBriefItems(ctx, brief.ID, []store.ReviewBriefItem{{ID: "bi-1", Key: "k", Kind: service.BriefKindUnverified, Severity: "low", Title: "No UI check", WhyHuman: "Only a person sees it.", CheckText: "Open the page.", Change: "new"}}, false, "")

	md := agentUIRequest(srv, http.MethodGet, "/api/review-briefs/"+brief.ID+"/markdown")
	if md.Code != http.StatusOK || !strings.Contains(md.Body.String(), "Unverified: No UI check") || !strings.HasPrefix(md.Header().Get("Content-Type"), "text/markdown") {
		t.Fatalf("markdown %d: %s", md.Code, md.Body.String())
	}
	counts := agentUIRequest(srv, http.MethodGet, "/api/reports/brief-outcomes")
	if counts.Code != http.StatusOK || !strings.Contains(counts.Body.String(), `"kind":"unverified"`) {
		t.Fatalf("counts %d: %s", counts.Code, counts.Body.String())
	}
	if got := agentUIRequest(srv, http.MethodPost, "/api/review-briefs/"+brief.ID+"/post"); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("post without the engine: %d", got.Code)
	}
	poster := &recordingBriefPoster{}
	srv.SetReviewBriefPoster(poster)
	got := agentUIRequest(srv, http.MethodPost, "/api/review-briefs/"+brief.ID+"/post")
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"comment_id":7`) || len(poster.posted) != 1 || poster.posted[0] != brief.ID {
		t.Fatalf("post %d: %s", got.Code, got.Body.String())
	}
}

// A loop's brief with no ready tour is a queue entry of its own: listed by
// the queue, opened, diffed and completed through its loop's ID.
func TestAReviewBriefEntryIsListedOpenedAndCompletedThroughTheAPI(t *testing.T) {
	srv, db, _, _ := newDocumentImageServer(t)
	srv.SetReviewService(service.NewReviewService(db, nil, nil))
	ctx := context.Background()
	loop, _, err := db.OpenReviewLoop(ctx, store.ReviewLoopOpen{Loop: store.ReviewLoop{OwnerKind: store.ReviewLoopOwnerRun, RunID: "wr-1", StepPath: "review/open",
		AttemptID: "a-1", HostTask: "task1", Repo: "acme/widget", Scope: "stack", Brief: true, CloneDir: t.TempDir() + "/gone"},
		PRs: []store.ReviewLoopPR{{Number: 12, Branch: "b", Base: "main"}}})
	if err != nil {
		t.Fatal(err)
	}
	brief, err := db.InsertReviewBrief(ctx, store.ReviewBrief{LoopID: loop.ID, RunID: "wr-1", AttemptID: "a-2", HostTask: "task1", TaskID: "task1", State: store.ReviewBriefBriefing})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceReviewBriefItems(ctx, brief.ID, nil, true, ""); err != nil {
		t.Fatal(err)
	}

	queue := agentUIRequest(srv, http.MethodGet, "/api/review/queue")
	var items []map[string]any
	if queue.Code != http.StatusOK || json.Unmarshal(queue.Body.Bytes(), &items) != nil || len(items) != 1 ||
		items[0]["kind"] != "brief" || items[0]["loop_id"] != loop.ID || items[0]["nothing_needed"] != true {
		t.Fatalf("queue %d: %s", queue.Code, queue.Body.String())
	}
	read := agentUIRequest(srv, http.MethodGet, "/api/review/briefs/"+loop.ID)
	var entry service.ReviewBriefEntryView
	if read.Code != http.StatusOK || json.Unmarshal(read.Body.Bytes(), &entry) != nil || entry.Brief.ID != brief.ID || entry.Summary != "PR #12: nothing needs you" {
		t.Fatalf("entry %d: %s", read.Code, read.Body.String())
	}
	if missing := agentUIRequest(srv, http.MethodGet, "/api/review/briefs/rl-none"); missing.Code != http.StatusNotFound {
		t.Fatalf("a missing loop: %d", missing.Code)
	}
	if diff := agentUIRequest(srv, http.MethodGet, "/api/review/briefs/"+loop.ID+"/diff"); diff.Code != http.StatusConflict {
		t.Fatalf("a swept clone's diff: %d %s", diff.Code, diff.Body.String())
	}
	if done := agentUIRequest(srv, http.MethodPost, "/api/review/briefs/"+loop.ID+"/complete"); done.Code != http.StatusNoContent {
		t.Fatalf("complete %d: %s", done.Code, done.Body.String())
	}
	if queue := agentUIRequest(srv, http.MethodGet, "/api/review/queue"); strings.TrimSpace(queue.Body.String()) != "[]" {
		t.Fatalf("after complete: %s", queue.Body.String())
	}
	// A brief with an open item is completed only once confirmed, naming it.
	open, err := db.InsertReviewBrief(ctx, store.ReviewBrief{LoopID: loop.ID, RunID: "wr-1", AttemptID: "a-3", HostTask: "task1", TaskID: "task1", State: store.ReviewBriefBriefing})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ReplaceReviewBriefItems(ctx, open.ID, []store.ReviewBriefItem{{ID: "bi-1", Key: "k", Kind: "decision", Severity: "low", Title: "One"}}, false, ""); err != nil {
		t.Fatal(err)
	}
	complete := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/review/briefs/"+loop.ID+"/complete", strings.NewReader(body)))
		return rec
	}
	for _, body := range []string{"", `{"acknowledge_open":"rb-old"}`} {
		if got := complete(body); got.Code != http.StatusConflict || !strings.Contains(got.Body.String(), `"open_items":1`) || !strings.Contains(got.Body.String(), open.ID) {
			t.Fatalf("complete with %q: %d %s", body, got.Code, got.Body.String())
		}
	}
	if got := complete(`{"acknowledge_open":"` + open.ID + `"}`); got.Code != http.StatusNoContent {
		t.Fatalf("confirmed: %d %s", got.Code, got.Body.String())
	}
	if items, _ := db.ListReviewBriefItems(ctx, open.ID); items[0].Outcome != service.BriefAcknowledged {
		t.Fatalf("item %+v", items[0])
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/review/briefs/bulk-remove", strings.NewReader(`{"loop_ids":[]}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("an empty bulk remove: %d", rec.Code)
	}
	// Undo: the completed entry comes back, its item still acknowledged.
	restore := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/review/briefs/bulk-restore", strings.NewReader(body)))
		return rec
	}
	if got := restore(`{"loop_ids":[]}`); got.Code != http.StatusBadRequest {
		t.Fatalf("an empty bulk restore: %d", got.Code)
	}
	if got := restore(`{"loop_ids":["` + loop.ID + `"]}`); got.Code != http.StatusOK || strings.TrimSpace(got.Body.String()) != `{"restored":1}` {
		t.Fatalf("restore %d: %s", got.Code, got.Body.String())
	}
	queue = agentUIRequest(srv, http.MethodGet, "/api/review/queue")
	if json.Unmarshal(queue.Body.Bytes(), &items) != nil || len(items) != 1 || items[0]["brief_id"] != open.ID || items[0]["brief_settled"] != float64(1) {
		t.Fatalf("after restore: %s", queue.Body.String())
	}
}
