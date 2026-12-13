package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

type fakeReviewShadows struct {
	loop string
	err  error
}

func (f *fakeReviewShadows) ShadowReviews(_ context.Context, loop string) (*service.ReviewShadowComparison, error) {
	f.loop = loop
	if f.err != nil {
		return nil, f.err
	}
	tokens := int64(700)
	return &service.ReviewShadowComparison{LoopID: loop, Shadows: []service.ReviewShadowColumn{{Eval: "presets", Variant: "scoped", Preset: "scoped"}},
		Passes: []service.ReviewShadowPassView{{Pass: 1, Real: service.ReviewShadowSide{State: "posted", Verdict: "clean"},
			Shadows: []service.ReviewShadowSide{{State: "captured", Verdict: "changes", Findings: 1, Tokens: &tokens}},
			Rows:    []service.ReviewShadowRow{{Shadows: []*service.ReviewShadowFinding{{PR: 7, Path: "a.go", End: 3, Severity: "nit", Title: "t"}}}}}}}, nil
}

// GET /api/review-loops/{loop}/shadows gives the loop's passes with its
// shadow reviews beside them, as the service reads them (LEG-1094).
func TestAReviewLoopGivesItsShadowReviews(t *testing.T) {
	t.Parallel()
	srv := New(nil, nil, nil, ":0")
	srv.SetAuthToken("secret")
	shadows := &fakeReviewShadows{}
	srv.SetReviewShadowReader(shadows)

	rec := getReviewPass(t, srv, "/api/review-loops/rl-1/shadows")
	want := `{"loop_id":"rl-1","shadows":[{"eval":"presets","variant":"scoped","preset":"scoped"}],"passes":[{"pass":1,` +
		`"real":{"state":"posted","verdict":"clean","findings":0,"blocking":0,"tokens":null,"wall_s":null,"prompt_chars":null},` +
		`"shadows":[{"state":"captured","verdict":"changes","findings":1,"blocking":0,"tokens":700,"wall_s":null,"prompt_chars":null}],` +
		`"rows":[{"real":null,"shadows":[{"pr":7,"path":"a.go","end":3,"severity":"nit","title":"t"}]}]}]}`
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != want {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if shadows.loop != "rl-1" {
		t.Fatalf("asked %s", shadows.loop)
	}
	shadows.err = fmt.Errorf("%w: loop rl-1", service.ErrReviewPassNotFound)
	if rec := getReviewPass(t, srv, "/api/review-loops/rl-1/shadows"); rec.Code != http.StatusNotFound {
		t.Errorf("missing: %d %s", rec.Code, rec.Body)
	}
	shadows.err = errors.New("disk on fire")
	if rec := getReviewPass(t, srv, "/api/review-loops/rl-1/shadows"); rec.Code != http.StatusInternalServerError {
		t.Errorf("failed: %d %s", rec.Code, rec.Body)
	}
}

// A server without review passes has no shadow reviews to give.
func TestShadowReviewsAreNotFoundWithoutReviewPasses(t *testing.T) {
	t.Parallel()
	srv := New(nil, nil, nil, ":0")
	srv.SetAuthToken("secret")
	if rec := getReviewPass(t, srv, "/api/review-loops/rl-1/shadows"); rec.Code != http.StatusNotFound {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}
