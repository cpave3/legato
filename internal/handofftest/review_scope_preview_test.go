package handofftest

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// LEG-1078: the review scope preview runs the deterministic review stages
// a pass starts with, starts no reviewer and writes nothing; under
// legato-v1 its prompt for a loop's next pass is what that pass then gets.

// previewChangesNothing previews the loop's next pass and checks it
// started no agent, pinned nothing, and recorded no pass, manifest or
// fingerprints.
func previewChangesNothing(t *testing.T, r reviewed, preset string) *service.ReviewScopePreview {
	t.Helper()
	ctx := context.Background()
	before := r.loop(t)
	spawned, pins := len(r.worker.Tmux.Spawned()), r.worker.Checkout.Pins()
	preview, err := r.worker.Reviews.PreviewLoop(ctx, r.loopID(t), preset)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.worker.Tmux.Spawned()) != spawned {
		t.Fatal("the preview started an agent")
	}
	if got := r.worker.Checkout.Pins(); !reflect.DeepEqual(got, pins) {
		t.Fatalf("the preview pinned %v; before %v", got, pins)
	}
	if after := r.loop(t); after.Pass != before.Pass || after.Phase != before.Phase {
		t.Fatalf("the loop moved from %+v to %+v", before, after)
	}
	next := before.Pass + 1
	if _, err := r.worker.Store.GetHandoffReviewPass(ctx, r.card, next); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("pass %d was recorded: %v", next, err)
	}
	if rows, err := r.worker.Store.ReviewPassFingerprints(ctx, r.card, next); err != nil || len(rows) != 0 {
		t.Fatalf("pass %d's fingerprints: %v, %v", next, rows, err)
	}
	if preview.Pass != next {
		t.Fatalf("previewed pass %d, want %d", preview.Pass, next)
	}
	return preview
}

// samePass checks the preview is what the pass recorded: its prompt byte
// for byte, and its manifest.
func samePass(t *testing.T, preview *service.ReviewScopePreview, pass store.HandoffReviewPass) {
	t.Helper()
	if pass.Prompt == nil || preview.Prompt != *pass.Prompt {
		t.Fatalf("the preview's prompt is not pass %d's:\n--- preview\n%s\n--- pass\n%v", pass.Pass, preview.Prompt, pass.Prompt)
	}
	want, err := json.Marshal(manifestOf(t, pass))
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(preview.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("the preview's manifest is not pass %d's:\n--- preview\n%s\n--- pass\n%s", pass.Pass, got, want)
	}
}

func TestTheScopePreviewOfALoopsLaterPassIsThePromptThatPassGets(t *testing.T) {
	t.Parallel()
	r := newReviewed(t, ReviewPassOptions{})
	r.finish(t)
	result, err := r.submit(t, service.ReviewSubmission{Summary: "A bug.", Findings: []service.SubmittedFinding{
		{PR: 7, Severity: "blocking", Title: "Retries never stop", Body: "The loop has no bound.", FailureScenario: "A login while the server is down never returns.", Place: &service.ReviewPlace{Path: "login.go", Line: 20}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	r.tick()
	for _, id := range r.feedbackIDs(t) {
		if id == result.Findings[0] {
			r.answer(t, id, service.AnswerFixed, "bounded the retries")
		} else {
			r.answer(t, id, service.AnswerSkipped, "")
		}
	}
	r.worker.Checkout.Commit(r.branch, "bbb222")
	r.worker.ReviewGitHub.OpenPR(7, r.branch, "bbb222")
	r.tick()

	preview := previewChangesNothing(t, r, "")
	if preview.Preset != service.ReviewPresetLegatoV1 || preview.PresetOverride || preview.Skipped {
		t.Fatalf("preview %+v", preview)
	}
	if len(preview.PRs) != 1 || preview.PRs[0].Number != 7 || preview.PRs[0].HeadSHA != "bbb222" {
		t.Fatalf("prs = %+v", preview.PRs)
	}
	if !strings.Contains(preview.Prompt, "## Since the last pass") || preview.Manifest.Baseline.Pass != 1 {
		t.Fatalf("pass 2 does not review since pass 1: baseline %+v\n%s", preview.Manifest.Baseline, preview.Prompt)
	}

	r.finish(t)
	if loop := r.loop(t); loop.Pass != 2 || loop.Phase != service.ReviewPhaseReviewing {
		t.Fatalf("loop %+v; want pass 2 reviewing", loop)
	}
	samePass(t, preview, r.pass(t, 2))
}

func TestTheScopePreviewOfALoopsFirstPassIsThePromptThatPassGets(t *testing.T) {
	t.Parallel()
	r := newReviewed(t, ReviewPassOptions{})
	r.worker.ReviewGitHub.Describe(7, "Bound the login retries", "The retries had no bound.")
	preview := previewChangesNothing(t, r, "")
	r.finish(t)
	samePass(t, preview, r.pass(t, 1))
}

func TestTheScopePreviewTakesAnotherPresetOrRefusesAnUnknownOne(t *testing.T) {
	t.Parallel()
	r := newReviewed(t, ReviewPassOptions{})
	preview := previewChangesNothing(t, r, service.ReviewPresetLegatoV1)
	if !preview.PresetOverride || preview.Preset != service.ReviewPresetLegatoV1 {
		t.Fatalf("preview %+v", preview)
	}
	_, err := r.worker.Reviews.PreviewLoop(context.Background(), r.loopID(t), "no-such-preset")
	var refused *service.WorkflowStepError
	if !errors.As(err, &refused) || refused.Code != service.ReviewRefusalUnknownPreset {
		t.Fatalf("err = %v; want unknown_preset", err)
	}
}

func TestTheScopePreviewOfAPullRequestReviewsItsStackFromAClonesItRemoves(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r := newStackRun(t)
	spawned := len(r.worker.Tmux.Spawned())

	preview, err := r.worker.Reviews.PreviewPR(ctx, "acme/widget", 22, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if preview.Pass != 1 || preview.LoopID != "" || len(preview.PRs) != 3 || preview.PRs[0].Number != 21 || preview.PRs[2].Number != 23 {
		t.Fatalf("preview %+v", preview)
	}
	if !strings.HasPrefix(preview.Prompt, "# Review pass 1 of acme/widget") || !strings.Contains(preview.Prompt, "### #23") {
		t.Fatalf("prompt:\n%s", preview.Prompt)
	}
	if preview.Manifest.Baseline.Pass != 0 || len(preview.Manifest.Partition) != 1 || len(preview.Manifest.Partition[0].PRs) != 3 {
		t.Fatalf("manifest %+v", preview.Manifest)
	}
	if len(r.worker.Tmux.Spawned()) != spawned {
		t.Fatal("the preview started an agent")
	}
	scratch := r.runs.Clones.Scratch()
	if len(scratch) != 1 {
		t.Fatalf("throwaway clones %v; want one", scratch)
	}
	if _, err := os.Stat(scratch[0]); !os.IsNotExist(err) {
		t.Fatalf("the throwaway clone %s is left behind: %v", scratch[0], err)
	}
	if loops, err := r.worker.Store.ListOpenReviewLoops(ctx); err != nil || len(loops) != 0 {
		t.Fatalf("loops = %+v, %v; the preview opened none", loops, err)
	}

	// Scope pr is the pull request alone.
	alone, err := r.worker.Reviews.PreviewPR(ctx, "acme/widget", 22, "pr", "")
	if err != nil || len(alone.PRs) != 1 || alone.PRs[0].Number != 22 {
		t.Fatalf("scope pr: %+v, %v", alone, err)
	}
}

// f-209658c8: a preview of a pull request clones and fetches, so one runs
// at a time in a process; a second is refused while it does, not queued.
func TestOnlyOneScopePreviewOfAPullRequestRunsAtATime(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r := newStackRun(t)
	r.runs.Clones.Hold, r.runs.Clones.Entered = make(chan struct{}), make(chan struct{}, 1)
	first := make(chan error, 1)
	go func() {
		_, err := r.worker.Reviews.PreviewPR(ctx, "acme/widget", 22, "", "")
		first <- err
	}()
	<-r.runs.Clones.Entered
	if _, err := r.worker.Reviews.PreviewPR(ctx, "acme/widget", 22, "pr", ""); !errors.Is(err, service.ErrReviewPreviewBusy) {
		t.Fatalf("a second preview while one runs: %v; want ErrReviewPreviewBusy", err)
	}
	close(r.runs.Clones.Hold)
	if err := <-first; err != nil {
		t.Fatalf("the first preview: %v", err)
	}
	r.runs.Clones.Hold = nil
	if _, err := r.worker.Reviews.PreviewPR(ctx, "acme/widget", 22, "pr", ""); err != nil {
		t.Fatalf("a preview after the first ended: %v", err)
	}
}
