package handofftest

import (
	"errors"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

// The whole refusal a later pass's reviewer is given today (LEG-1064): one
// submission that breaks every check of a submission at once, the D3
// refusal of a new blocking finding outside what changed included.
func TestGoldenRefusalOfASubmissionThatBreaksEveryCheck(t *testing.T) {
	t.Parallel()
	r := newReviewed(t, ReviewPassOptions{})
	r.finish(t)
	blocking := func(title string) service.SubmittedFinding {
		return service.SubmittedFinding{PR: 7, Severity: "blocking", Title: title, Body: "x", FailureScenario: "y"}
	}
	first, err := r.submit(t, service.ReviewSubmission{Summary: "Four bugs.", Findings: []service.SubmittedFinding{
		blocking("Retries never stop"), blocking("The session is not cleared"), blocking("The cookie is not secure"), blocking("The error is swallowed"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	r.tick()
	for _, id := range r.feedbackIDs(t) {
		r.answer(t, id, service.AnswerFixed, "")
	}
	// The author fixed login.go and rebased onto a main that changed
	// session.go: the diff since pass 1 has both, the pull request's own
	// diff only login.go.
	r.worker.Checkout.File("session.go", 60)
	r.worker.Checkout.Unreadable("broken.go")
	r.worker.Checkout.Commit(r.branch, "bbb222")
	r.worker.Checkout.Change("bbb222", "login.go", 18, 24)
	r.worker.Checkout.Change("bbb222", "session.go", 1, 60)
	r.worker.ReviewGitHub.Diff("bbb222", "login.go", 10, 30)
	r.worker.ReviewGitHub.OpenPR(7, r.branch, "bbb222")
	r.tick()
	r.finish(t)

	nit := func(place *service.ReviewPlace) service.SubmittedFinding {
		return service.SubmittedFinding{PR: 7, Severity: "nit", Title: "A nit", Body: "x", Place: place}
	}
	upstream := blocking("Sessions never expire")
	upstream.Place = &service.ReviewPlace{Path: "session.go", Line: 12}
	_, err = r.submit(t, service.ReviewSubmission{Summary: "  ",
		Findings: []service.SubmittedFinding{
			{PR: 99, Severity: "nit", Title: "Elsewhere", Body: "x"},           // not a pull request of this review
			{PR: 7, Severity: "major", Title: " ", Body: "x"},                  // severity; title and body
			{PR: 7, Severity: "blocking", Title: "No scenario", Body: "x"},     // failure_scenario
			nit(&service.ReviewPlace{Path: "login.go", Line: 3, Side: "UP"}),   // side
			nit(&service.ReviewPlace{Path: "login.go", StartLine: 9, Line: 3}), // a place's path and lines
			nit(&service.ReviewPlace{Path: "broken.go", Line: 3}),              // reading the file
			nit(&service.ReviewPlace{Path: "missing.go", Line: 3}),             // no such file at the head
			nit(&service.ReviewPlace{Path: "login.go", Line: 400}),             // past the file's end
			upstream, // D3: not on what changed in its own diff
		},
		Rulings: []service.SubmittedRuling{
			{Finding: "f-nothing", Status: "resolved", Reason: "x"}, // not an open blocking finding
			{Finding: first.Findings[0], Status: "maybe", Reason: "x"},
			{Finding: first.Findings[1], Status: "open"},
			{Finding: first.Findings[2], Status: "resolved"},
			// first.Findings[3]: no ruling
		},
	})
	var refused *service.ReviewSubmissionError
	if !errors.As(err, &refused) {
		t.Fatalf("err = %v; want a refusal", err)
	}
	names := r.names()
	for i, id := range first.Findings {
		names[id] = "<finding-" + string(rune('1'+i)) + ">"
	}
	assertGolden(t, "refusal-every-check", scrub(err.Error(), names)+"\n")
}

// The refusal's order today (LEG-1069): per finding, its shape problems
// then its placement problems; a finding on a pull request not in the
// review gets that one problem and no other.
func TestGoldenRefusalInterleavesEachFindingsShapeAndPlacement(t *testing.T) {
	t.Parallel()
	r := newReviewed(t, ReviewPassOptions{})
	r.finish(t)
	_, err := r.submit(t, service.ReviewSubmission{Summary: "",
		Findings: []service.SubmittedFinding{
			{PR: 7, Severity: "major", Title: " ", Body: "x", Place: &service.ReviewPlace{Path: "login.go", Line: 3, Side: "UP"}},
			{PR: 99, Severity: "major", Title: " ", Body: "x", Place: &service.ReviewPlace{Path: "login.go", Line: 3, Side: "UP"}},
			{PR: 7, Severity: "blocking", Title: "No scenario", Body: "x", Place: &service.ReviewPlace{Path: "login.go", Line: 400}},
			{PR: 7, Severity: "nit", Title: "", Body: "x", Place: &service.ReviewPlace{Path: "missing.go", Line: 3}},
		},
	})
	var refused *service.ReviewSubmissionError
	if !errors.As(err, &refused) {
		t.Fatalf("err = %v; want a refusal", err)
	}
	assertGolden(t, "refusal-interleaved", scrub(err.Error(), r.names())+"\n")
}
