package handofftest

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

// LEG-1097: a preset with the fingerprints Baseline module tells "the
// author changed this file" from "main moved under it": after a rebase onto
// a moved main that also edits one file, pass 2 lists that file alone, its
// manifest records it, and D3 accepts a blocking finding anywhere in it
// while one on an unchanged file outside the line diff is refused as
// before. The loop was never approved, so legato-v1's range-diff never ran.

func newFingerprinted(t *testing.T) reviewed {
	t.Helper()
	spec := service.LegatoV1ReviewPreset()
	spec.Name = "fingerprinted"
	spec.Stages[service.ReviewBaselineStage] = []service.ReviewModuleChoice{{Module: "fingerprints"}}
	preset, err := service.BuiltinReviewModules().Resolve(spec)
	if err != nil {
		t.Fatal(err)
	}
	r := newReviewed(t, ReviewPassOptions{
		Presets: func(context.Context, string) (service.ResolvedReviewPreset, error) { return preset, nil },
	})
	r.worker.Checkout.File("util.go", 40)
	r.worker.Checkout.Fingerprint("aaa111", "login.go", "login-1")
	r.worker.Checkout.Fingerprint("aaa111", "util.go", "util")
	return r
}

func TestARebaseThatEditsOneFileListsThatFileAlone(t *testing.T) {
	t.Parallel()
	r := newFingerprinted(t)
	finding := changesPass(t, r, "The loop has no bound.")
	r.answer(t, finding, service.AnswerFixed, "bounded the retries")
	// Rebased onto a main that moved, and login.go edited: util.go keeps
	// its patch, though main's lines make the diff since pass 1 touch it.
	r.worker.Checkout.Commit(r.branch, "bbb222")
	r.worker.Checkout.Fingerprint("bbb222", "login.go", "login-2")
	r.worker.Checkout.Fingerprint("bbb222", "util.go", "util")
	r.worker.Checkout.ChangeSince("aaa111", "bbb222", "login.go", 18, 24)
	r.worker.Checkout.ChangeSince("aaa111", "bbb222", "util.go", 30, 35)
	r.worker.ReviewGitHub.OpenPR(7, r.branch, "bbb222")
	r.tick()
	r.finish(t)

	brief := lastBrief(t, r.worker)
	for _, want := range []string{"### Files changed since pass 1", "- #7: `login.go` (changed)\n", "You may still read anything"} {
		if !strings.Contains(brief, want) {
			t.Errorf("pass 2's brief lacks %q:\n%s", want, brief)
		}
	}
	if strings.Contains(brief, "`util.go`") {
		t.Errorf("pass 2's brief lists util.go, whose patch did not change:\n%s", brief)
	}
	m := manifestOf(t, r.pass(t, 2))
	want := []service.ReviewChangedFiles{{PR: 7, Files: []service.ReviewChangedFile{{Path: "login.go", Reason: service.ReviewChangedPatch}}}}
	if m.Baseline.Pass != 1 || m.Baseline.Module != "fingerprints" || !reflect.DeepEqual(m.Baseline.Changed, want) {
		t.Fatalf("the manifest's baseline = %+v", m.Baseline)
	}

	blocking := func(path string, line int) service.SubmittedFinding {
		return service.SubmittedFinding{PR: 7, Severity: "blocking", Title: "In " + path, Body: "x", FailureScenario: "y",
			Place: &service.ReviewPlace{Path: path, Line: line}}
	}
	ruling := []service.SubmittedRuling{{Finding: finding, Status: "resolved", Reason: "the retries are bounded"}}
	// login.go changed: a finding anywhere in it is on what changed.
	// util.go did not: line 3 is outside the diff since pass 1, refused.
	_, err := r.submit(t, service.ReviewSubmission{Summary: "s", Findings: []service.SubmittedFinding{blocking("login.go", 3), blocking("util.go", 3)}, Rulings: ruling})
	var refused *service.ReviewSubmissionError
	if !errors.As(err, &refused) || len(refused.Problems) != 1 || !strings.HasPrefix(refused.Problems[0], "findings[1]:") {
		t.Fatalf("err = %v; want util.go's finding alone refused", err)
	}
	result, err := r.submit(t, service.ReviewSubmission{Summary: "s", Findings: []service.SubmittedFinding{blocking("login.go", 3)}, Rulings: ruling})
	if err != nil || result.Verdict != service.VerdictChanges {
		t.Fatalf("submit = %+v, %v", result, err)
	}
}
