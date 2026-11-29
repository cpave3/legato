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
