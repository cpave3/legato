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

	"github.com/cpave3/legato/internal/service"
)

type fakeReviewPasses struct {
	loop string
	pass int
	err  error
}

func (f *fakeReviewPasses) PassGiven(_ context.Context, loop string, pass int) (*service.ReviewPassGiven, error) {
	f.loop, f.pass = loop, pass
	if f.err != nil {
		return nil, f.err
	}
	prompt := "Review pass 2."
	return &service.ReviewPassGiven{LoopID: loop, Pass: pass, State: "posted", Preset: "careful", Digest: "sha256:two", BaselinePass: 1,
		Manifest: json.RawMessage(`{"preset":"careful"}`), Prompt: &prompt}, nil
}

func getReviewPass(t *testing.T, srv *Server, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("Authorization", "Bearer secret")
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

// GET /api/review-loops/{loop}/passes/{n} gives a pass's manifest and
// prompt as the service reads them (LEG-1076).
func TestAReviewPassGivesItsManifestAndPrompt(t *testing.T) {
	t.Parallel()
	srv := New(nil, nil, nil, ":0")
	srv.SetAuthToken("secret")
	passes := &fakeReviewPasses{}
	srv.SetReviewPassReader(passes)

	rec := getReviewPass(t, srv, "/api/review-loops/rl-1/passes/2")
	want := `{"loop_id":"rl-1","pass":2,"state":"posted","preset":"careful","digest":"sha256:two","baseline_pass":1,"manifest":{"preset":"careful"},"prompt":"Review pass 2."}`
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != want {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if passes.loop != "rl-1" || passes.pass != 2 {
		t.Fatalf("asked %s pass %d", passes.loop, passes.pass)
	}

	for _, bad := range []string{"0", "x", "-1"} {
		if rec := getReviewPass(t, srv, "/api/review-loops/rl-1/passes/"+bad); rec.Code != http.StatusBadRequest {
			t.Errorf("pass %s: %d %s", bad, rec.Code, rec.Body)
		}
	}
	passes.err = fmt.Errorf("%w: loop rl-1 has no pass 9", service.ErrReviewPassNotFound)
	if rec := getReviewPass(t, srv, "/api/review-loops/rl-1/passes/9"); rec.Code != http.StatusNotFound {
		t.Errorf("missing: %d %s", rec.Code, rec.Body)
	}
	passes.err = errors.New("disk on fire")
	if rec := getReviewPass(t, srv, "/api/review-loops/rl-1/passes/9"); rec.Code != http.StatusInternalServerError {
		t.Errorf("failed: %d %s", rec.Code, rec.Body)
	}
}

// A server without review passes has none to give.
func TestAReviewPassIsNotFoundWithoutReviewPasses(t *testing.T) {
	t.Parallel()
	srv := New(nil, nil, nil, ":0")
	srv.SetAuthToken("secret")
	if rec := getReviewPass(t, srv, "/api/review-loops/rl-1/passes/1"); rec.Code != http.StatusNotFound {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}
