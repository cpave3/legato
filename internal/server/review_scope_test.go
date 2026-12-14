package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

type fakeReviewScope struct{ asked []string }

func (f *fakeReviewScope) PreviewLoop(_ context.Context, loopID, preset string) (*service.ReviewScopePreview, error) {
	f.asked = append(f.asked, "loop "+loopID+" "+preset)
	switch loopID {
	case "rl-gone":
		return nil, fmt.Errorf("no review loop: %w", store.ErrNotFound)
	case "rl-closed":
		return nil, fmt.Errorf("closed: %w", store.ErrReviewLoopClosed)
	case "rl-preset":
		return nil, &service.WorkflowStepError{Code: service.ReviewRefusalUnknownPreset, Message: "no preset x"}
	}
	return &service.ReviewScopePreview{LoopID: loopID, Pass: 2, Prompt: "# Review pass 2"}, nil
}

func (f *fakeReviewScope) PreviewPR(_ context.Context, repo string, number int, scope, preset string) (*service.ReviewScopePreview, error) {
	f.asked = append(f.asked, fmt.Sprintf("pr %s %d %s %s", repo, number, scope, preset))
	if repo == "acme/busy" {
		return nil, service.ErrReviewPreviewBusy
	}
	return &service.ReviewScopePreview{Repo: repo, Pass: 1, Prompt: "# Review pass 1"}, nil
}

// LEG-1078: the web UI's scope preview, of a loop's next pass and of a
// pull request's first.
func TestTheReviewScopePreviewIsServedForALoopAndAPullRequest(t *testing.T) {
	t.Parallel()
	srv := New(nil, nil, nil, ":0")
	srv.SetAuthToken("secret")
	if rec := getReviewPass(t, srv, "/api/review-loops/rl-1/scope"); rec.Code != http.StatusNotFound {
		t.Fatalf("without review passes: %d %s", rec.Code, rec.Body)
	}
	fake := &fakeReviewScope{}
	srv.SetReviewScope(fake)

	rec := getReviewPass(t, srv, "/api/review-loops/rl-1/scope?preset=ocr-style")
	var got service.ReviewScopePreview
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.Prompt != "# Review pass 2" {
		t.Fatalf("loop: %d %s", rec.Code, rec.Body)
	}
	rec = getReviewPass(t, srv, "/api/review-scope?repo=acme/widget&pr=12&scope=pr")
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.Pass != 1 {
		t.Fatalf("pr: %d %s", rec.Code, rec.Body)
	}
	for path, code := range map[string]int{
		"/api/review-loops/rl-gone/scope":         http.StatusNotFound,
		"/api/review-loops/rl-closed/scope":       http.StatusConflict,
		"/api/review-loops/rl-preset/scope":       http.StatusBadRequest,
		"/api/review-scope?repo=acme/widget":      http.StatusBadRequest,
		"/api/review-scope?repo=nope&pr=12":       http.StatusBadRequest,
		"/api/review-scope?repo=acme/widget&pr=x": http.StatusBadRequest,
		"/api/review-scope?repo=acme/busy&pr=12":  http.StatusConflict,
	} {
		if rec := getReviewPass(t, srv, path); rec.Code != code {
			t.Errorf("%s: %d %s; want %d", path, rec.Code, rec.Body, code)
		}
	}
	if fake.asked[0] != "loop rl-1 ocr-style" || fake.asked[1] != "pr acme/widget 12 pr " {
		t.Fatalf("asked %q", fake.asked)
	}
}
