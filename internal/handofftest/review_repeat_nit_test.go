package handofftest

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// LEG-1101: the repeat-nit Finding post-processor leaves out a nit an
// earlier finding of the loop already covers, keeps it on the pass as a
// repeated nit, and coverage-line counts it.

func repeatNitPreset(t *testing.T) service.ResolvedReviewPreset {
	t.Helper()
	spec := service.LegatoV1ReviewPreset()
	spec.Name = "nits"
	spec.Stages[service.ReviewFindingPostProcessorsStage] = []service.ReviewModuleChoice{{Module: "repeat-nit"}, {Module: "coverage-line"}}
	preset, err := service.BuiltinReviewModules().Resolve(spec)
	if err != nil {
		t.Fatal(err)
	}
	return preset
}

func TestARepeatedNitIsKeptOnThePassAndNotPosted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	preset := repeatNitPreset(t)
	r := newReviewed(t, ReviewPassOptions{
		Presets: func(context.Context, string) (service.ResolvedReviewPreset, error) { return preset, nil },
	})
	r.worker.Checkout.Change("aaa111", "login.go", 1, 50)
	r.finish(t)
	first, err := r.submit(t, service.ReviewSubmission{Summary: "One bug.", Findings: []service.SubmittedFinding{
		{PR: 7, Severity: "blocking", Title: "Retries never stop", Body: "No bound.", FailureScenario: "A login never returns.", Place: &service.ReviewPlace{Path: "login.go", Line: 5}},
		{PR: 7, Severity: "nit", Title: "Name the retry", Body: "Call it maxRetries.", Place: &service.ReviewPlace{Path: "login.go", StartLine: 12, Line: 20}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	blocking, earlierNit := first.Findings[0], first.Findings[1]
	r.tick()
	r.answer(t, blocking, service.AnswerFixed, "bounded")
	for _, item := range mustFeedback(t, r).Items {
		if item.ID != blocking {
			r.answer(t, item.ID, service.AnswerSkipped, "")
		}
	}
	r.worker.Checkout.Commit(r.branch, "bbb222")
	r.worker.Checkout.Change("bbb222", "login.go", 1, 50)
	r.worker.ReviewGitHub.OpenPR(7, r.branch, "bbb222")
	r.tick()
	r.finish(t)

	again := service.SubmittedFinding{PR: 7, Severity: "nit", Title: "Name the retry again", Body: "x", Place: &service.ReviewPlace{Path: "login.go", StartLine: 10, Line: 20}}
	apart := service.SubmittedFinding{PR: 7, Severity: "nit", Title: "Wrap the error", Body: "x", Place: &service.ReviewPlace{Path: "login.go", StartLine: 30, Line: 40}}
	sameLines := service.SubmittedFinding{PR: 7, Severity: "blocking", Title: "The bound is off by one", Body: "x", FailureScenario: "y",
		Place: &service.ReviewPlace{Path: "login.go", StartLine: 12, Line: 20}}
	second, err := r.submit(t, service.ReviewSubmission{Summary: "Nearly.", Findings: []service.SubmittedFinding{again, apart, sameLines},
		Rulings: []service.SubmittedRuling{{Finding: blocking, Status: "resolved", Reason: "bounded"}}})
	if err != nil || second.Verdict != service.VerdictChanges || len(second.Findings) != 2 {
		t.Fatalf("second pass = %+v, %v", second, err)
	}

	posted := r.worker.ReviewGitHub.Posted()
	var titles []string
	for _, f := range posted[len(posted)-1].Findings {
		titles = append(titles, f.Title)
	}
	if len(titles) != 2 || !strings.Contains(titles[0], "Wrap the error") || !strings.Contains(titles[1], "The bound is off by one") {
		t.Fatalf("posted findings %q; want the nit apart and the blocking finding", titles)
	}
	if want := []string{"1 repeated nit left out."}; !reflect.DeepEqual(posted[len(posted)-1].BodyLines, want) {
		t.Fatalf("body lines %q, want %q", posted[len(posted)-1].BodyLines, want)
	}

	loopID := r.loop(t).LoopID
	repeated, err := r.worker.Store.ListReviewLoopRepeatedNits(ctx, loopID)
	if err != nil || len(repeated) != 1 {
		t.Fatalf("repeated = %+v, %v", repeated, err)
	}
	if got := repeated[0]; got.Pass != 2 || got.Status != store.ReviewFindingRepeated || got.Repeats != earlierNit || got.Title != again.Title || got.StartLine != 10 {
		t.Fatalf("repeated nit = %+v; want pass 2's, repeating %s", got, earlierNit)
	}
	findings, _ := r.worker.Store.ListHandoffReviewFindings(ctx, r.card)
	if slices.ContainsFunc(findings, func(f store.HandoffReviewFinding) bool { return f.Title == again.Title }) {
		t.Fatalf("the repeated nit is listed as a finding: %+v", findings)
	}
	for _, item := range mustFeedback(t, r).Items {
		if item.Title == again.Title {
			t.Fatalf("the repeated nit was raised to the author: %+v", item)
		}
	}
}

func mustFeedback(t *testing.T, r reviewed) service.ReviewFeedbackView {
	t.Helper()
	view, err := service.ReviewFeedback(context.Background(), r.worker.Store, r.card)
	if err != nil {
		t.Fatal(err)
	}
	return view
}
