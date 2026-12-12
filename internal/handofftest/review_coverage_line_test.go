package handofftest

import (
	"context"
	"reflect"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

// LEG-1084: a Finding post-processor may add lines to each pull request's
// review body; coverage-line says what the pass read of each, from its
// manifest.

func TestCoverageLineAddsALineToThePostedReview(t *testing.T) {
	t.Parallel()
	spec := service.LegatoV1ReviewPreset()
	spec.Name = "covered"
	spec.Stages[service.ReviewFileAnnotatorsStage] = []service.ReviewModuleChoice{{Module: "skim-builtin"}}
	spec.Stages[service.ReviewFindingPostProcessorsStage] = []service.ReviewModuleChoice{{Module: "coverage-line"}}
	preset, err := service.BuiltinReviewModules().Resolve(spec)
	if err != nil {
		t.Fatal(err)
	}
	r := newReviewed(t, ReviewPassOptions{
		Presets: func(context.Context, string) (service.ResolvedReviewPreset, error) { return preset, nil },
	})
	r.worker.Checkout.Change("aaa111", "login.go", 18, 24)
	r.worker.Checkout.Stat("aaa111", "go.sum", 3, 1, false)
	r.finish(t)
	if _, err := r.submit(t, service.ReviewSubmission{Summary: "Looks right."}); err != nil {
		t.Fatal(err)
	}

	line := "2 files in this pull request: 1 read; 1 skimmed (lockfile)."
	posted := r.worker.ReviewGitHub.Posted()
	if len(posted) != 1 || !reflect.DeepEqual(posted[0].BodyLines, []string{line}) {
		t.Fatalf("posted %+v", posted)
	}
	m := manifestOf(t, r.pass(t, 1))
	if want := []service.ReviewManifestBodyLine{{Module: "coverage-line", PR: 7, Text: line}}; !reflect.DeepEqual(m.BodyLines, want) {
		t.Fatalf("the manifest's body lines = %+v, want %+v", m.BodyLines, want)
	}
}

func TestALegatoV1ReviewHasNoBodyLines(t *testing.T) {
	t.Parallel()
	r := newReviewed(t, ReviewPassOptions{})
	r.finish(t)
	if _, err := r.submit(t, service.ReviewSubmission{Summary: "Looks right."}); err != nil {
		t.Fatal(err)
	}
	posted := r.worker.ReviewGitHub.Posted()
	if len(posted) != 1 || posted[0].BodyLines != nil {
		t.Fatalf("posted %+v", posted)
	}
	if m := manifestOf(t, r.pass(t, 1)); m.BodyLines != nil {
		t.Fatalf("the manifest's body lines = %+v", m.BodyLines)
	}
}
