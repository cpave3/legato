package main

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// fakeScopePreviewer records what the command asked to preview.
type fakeScopePreviewer struct{ asked []string }

func (f *fakeScopePreviewer) PreviewLoop(_ context.Context, loopID, preset string) (*service.ReviewScopePreview, error) {
	f.asked = append(f.asked, "loop "+loopID+" "+preset)
	if loopID == "rl-gone" {
		return nil, fmt.Errorf("no review loop rl-gone: %w", store.ErrNotFound)
	}
	return &service.ReviewScopePreview{Repo: "acme/widget", LoopID: loopID, Pass: 2, Preset: "legato-v1", Digest: "sha256:v1",
		PRs:      []service.ReviewScopePreviewPR{{Number: 12, Branch: "feature/x", Base: "main", HeadSHA: "bbb222"}},
		Manifest: service.ReviewPassManifest{Baseline: service.ReviewManifestBaseline{Pass: 1, Module: "last-posted-pass"}},
		Prompt:   "# Review pass 2 of acme/widget\n"}, nil
}

func (f *fakeScopePreviewer) PreviewPR(_ context.Context, repo string, number int, scope, preset string) (*service.ReviewScopePreview, error) {
	f.asked = append(f.asked, fmt.Sprintf("pr %s %d %s %s", repo, number, scope, preset))
	return &service.ReviewScopePreview{Repo: repo, Pass: 1, Preset: preset, Prompt: "# Review pass 1 of " + repo + "\n"}, nil
}

func previewWith(t *testing.T) *fakeScopePreviewer {
	t.Helper()
	fake := &fakeScopePreviewer{}
	old := newReviewScopePreviewer
	newReviewScopePreviewer = func(*config.Config, *store.Store) (reviewScopePreviewer, error) { return fake, nil }
	t.Cleanup(func() { newReviewScopePreviewer = old })
	return fake
}

func TestReviewPassScopePreviewsALoopOrAPullRequest(t *testing.T) {
	reviewPassStore(t)
	outsideASession(t)
	fake := previewWith(t)

	out, code := runCLICaptured(t, "review-pass", "scope", "rl-1a2b", "--preset", "ocr-style")
	if code != 0 || !strings.Contains(out, "Review pass 2 of acme/widget#12 (loop rl-1a2b)") || !strings.Contains(out, "Baseline: pass 1 (last-posted-pass)") ||
		!strings.HasSuffix(strings.TrimSpace(out), "# Review pass 2 of acme/widget") {
		t.Fatalf("loop: exit %d, out %s", code, out)
	}
	out, code = runCLICaptured(t, "review-pass", "scope", "acme/widget#12", "--scope", "pr", "--json")
	if code != 0 || !strings.Contains(out, `"prompt":"# Review pass 1 of acme/widget\n"`) {
		t.Fatalf("pr: exit %d, out %s", code, out)
	}
	want := []string{"loop rl-1a2b ocr-style", "pr acme/widget 12 pr "}
	if strings.Join(fake.asked, "|") != strings.Join(want, "|") {
		t.Fatalf("asked %q, want %q", fake.asked, want)
	}
}

func TestReviewPassScopeRefusals(t *testing.T) {
	reviewPassStore(t)
	outsideASession(t)
	previewWith(t)
	for _, c := range []struct {
		args []string
		code string
	}{
		{[]string{"review-pass", "scope", "--json"}, "missing_argument"},
		{[]string{"review-pass", "scope", "rl-1a2b", "--scope", "pr", "--json"}, "invalid_argument"},
		{[]string{"review-pass", "scope", "rl-gone", "--json"}, "loop_not_found"},
	} {
		out, code := runCLICaptured(t, c.args...)
		if code == 0 || !strings.Contains(out, `"code":"`+c.code+`"`) {
			t.Errorf("%v: exit %d, out %s; want %s", c.args, code, out, c.code)
		}
	}
	t.Setenv("LEGATO_TASK_ID", "task-1")
	t.Setenv("LEGATO_EXECUTION_ID", "ex-1")
	if out, code := runCLICaptured(t, "review-pass", "scope", "rl-1a2b", "--json"); code != exitForbidden || !strings.Contains(out, "scope_in_session") {
		t.Fatalf("in a session: exit %d, out %s", code, out)
	}
}
