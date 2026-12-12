package service

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// fakePassRecords are what earlier passes recorded: their pull requests
// and their fingerprints, by pass.
type fakePassRecords struct {
	prs          map[int][]store.HandoffReviewPR
	fingerprints map[int][]store.ReviewPassFingerprint
}

func (r fakePassRecords) ListHandoffReviewPRs(_ context.Context, _ string, pass int) ([]store.HandoffReviewPR, error) {
	return r.prs[pass], nil
}

func (r fakePassRecords) ReviewPassFingerprints(_ context.Context, _ string, pass int) ([]store.ReviewPassFingerprint, error) {
	return r.fingerprints[pass], nil
}

func fp(pr int, path, id string) store.ReviewPassFingerprint {
	return store.ReviewPassFingerprint{PR: pr, Path: path, Status: "M", PatchID: id}
}

// fingerprintsBaselineFixture is pass 3 of a stack of #7, #8 and #9, whose
// pass 2 was posted. Since then #7 was rebased onto a moved main and one
// file edited, one added and one dropped; #8 is new to the loop; pass 2
// recorded no fingerprints of #9.
func fingerprintsBaselineFixture() ReviewBaselineInput {
	base := ReviewStageInput{Loop: ReviewLoop{TaskID: "loop-1"}, Pass: 3,
		Layers: []store.HandoffReviewPR{{Number: 7, BaseSHA: "m2"}, {Number: 8, BaseSHA: "w2"}, {Number: 9, BaseSHA: "u2"}}}
	return ReviewBaselineInput{
		ReviewStageInput: base,
		Passes:           []store.HandoffReviewPass{{Pass: 1, State: ReviewPassPosted}, {Pass: 2, State: ReviewPassPosted}},
		Fingerprints: []store.ReviewPassFingerprint{
			fp(7, "a.go", "same"), fp(7, "b.go", "edited"), fp(7, "c.go", "added"),
			fp(8, "x.go", "x"),
			fp(9, "u.go", "u"),
		},
		Recorded: fakePassRecords{
			prs: map[int][]store.HandoffReviewPR{2: {{Number: 7, BaseSHA: "m1"}, {Number: 9, BaseSHA: "u1"}}},
			fingerprints: map[int][]store.ReviewPassFingerprint{2: {
				fp(7, "a.go", "same"), fp(7, "b.go", "before"), fp(7, "d.go", "dropped"),
			}},
		},
	}
}

func TestFingerprintsCountsAFileChangedWhenItsPatchIsNewDiffersOrHasGone(t *testing.T) {
	t.Parallel()
	got, err := fingerprintsBaseline{}.Baseline(context.Background(), fingerprintsBaselineFixture())
	if err != nil {
		t.Fatal(err)
	}
	want := ReviewBaseline{Pass: 2, Changed: []ReviewChangedFiles{
		// a.go's patch is the one pass 2 saw: only main moved under it.
		{PR: 7, Files: []ReviewChangedFile{{Path: "b.go", Reason: ReviewChangedPatch}, {Path: "c.go", Reason: ReviewChangedNew}, {Path: "d.go", Reason: ReviewChangedGone}}},
		// A pull request pass 2 did not pin is new in full.
		{PR: 8, Files: []ReviewChangedFile{{Path: "x.go", Reason: ReviewChangedNew}}},
		// #9: pass 2 recorded none of it, so nothing is known.
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("baseline = %+v\nwant       %+v", got, want)
	}
}

func TestFingerprintsComparesNothingWithoutABaselineOrWhatThisPassRecorded(t *testing.T) {
	t.Parallel()
	first := fingerprintsBaselineFixture()
	first.Passes = nil
	if got, err := (fingerprintsBaseline{}).Baseline(context.Background(), first); err != nil || !reflect.DeepEqual(got, ReviewBaseline{}) {
		t.Fatalf("no baseline: %+v, %v", got, err)
	}
	unread := fingerprintsBaselineFixture()
	unread.Fingerprints = []store.ReviewPassFingerprint{fp(8, "x.go", "x")}
	got, err := fingerprintsBaseline{}.Baseline(context.Background(), unread)
	if err != nil || !reflect.DeepEqual(got.Changed, []ReviewChangedFiles{{PR: 8, Files: []ReviewChangedFile{{Path: "x.go", Reason: ReviewChangedNew}}}}) {
		t.Fatalf("#7 not read this pass: %+v, %v", got, err)
	}
	none := fingerprintsBaselineFixture()
	none.Recorded = nil
	if got, err := (fingerprintsBaseline{}).Baseline(context.Background(), none); err != nil || !reflect.DeepEqual(got, ReviewBaseline{Pass: 2}) {
		t.Fatalf("no records: %+v, %v", got, err)
	}
}

func TestTheFingerprintsModuleIsBuiltInButNotInLegatoV1(t *testing.T) {
	t.Parallel()
	m, ok := BuiltinReviewModules().Lookup(ReviewBaselineStage, "fingerprints")
	if !ok || m.Version != 1 || !m.Deterministic {
		t.Fatalf("fingerprints = %+v, %v", m, ok)
	}
	if p := legatoV1Resolved(); p.Module(ReviewBaselineStage).Name != "last-posted-pass" {
		t.Fatalf("legato-v1's baseline is %s", p.Module(ReviewBaselineStage).Name)
	}
}

func TestTheSinceLastPassSectionListsTheChangedFilesByPullRequest(t *testing.T) {
	t.Parallel()
	in := reviewPromptFixture(ReviewStageInput{Loop: ReviewLoop{TaskID: "loop-1", Repo: "acme/widgets"}, Pass: 2})
	in.Baseline.Changed = []ReviewChangedFiles{{PR: 7, Files: []ReviewChangedFile{{Path: "login.go", Reason: ReviewChangedPatch}, {Path: "old.go", Reason: ReviewChangedGone}}}}
	got := v1SinceLastPass(in)
	for _, want := range []string{
		"### Files changed since pass 1",
		"- #7: `login.go` (changed), `old.go` (gone)",
		"- #8: Legato could not compare its files",
		"You may still read anything",
		"a blocking finding anywhere in a listed file is on what changed",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("section lacks %q:\n%s", want, got)
		}
	}
	in.Baseline.Changed = []ReviewChangedFiles{{PR: 7, Files: []ReviewChangedFile{}}, {PR: 8, Files: []ReviewChangedFile{}}}
	if got := v1SinceLastPass(in); !strings.Contains(got, "- #7: none") || !strings.Contains(got, "- #8: none") {
		t.Errorf("no file changed:\n%s", got)
	}
	in.Baseline.Changed = nil
	if got := v1SinceLastPass(in); strings.Contains(got, "Files changed since") {
		t.Errorf("no changed set, yet a list:\n%s", got)
	}
}

func TestSinceLastPassAcceptsABlockingFindingAnywhereInAChangedFile(t *testing.T) {
	t.Parallel()
	in := submissionFixture()
	in.Checkout = fakeSubmissionCheckout{lines: map[string]int{"login.go": 40, "util.go": 40}, changed: map[string][][2]int{"login.go": {{18, 24}}}}
	in.Baseline.Changed = []ReviewChangedFiles{{PR: 7, Files: []ReviewChangedFile{{Path: "login.go", Reason: ReviewChangedPatch}}}}
	in.Submission.Findings = []SubmittedFinding{
		{PR: 7, Severity: SeverityBlocking, Title: "Anywhere in login.go", Body: "x", FailureScenario: "y", Place: &ReviewPlace{Path: "login.go", Line: 3}},
		{PR: 7, Severity: SeverityBlocking, Title: "In util.go, unchanged", Body: "x", FailureScenario: "y", Place: &ReviewPlace{Path: "util.go", Line: 3}},
	}
	report, err := submissionSinceLastPass{}.Check(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Problems) != 1 || report.Problems[0].Finding != 1 {
		t.Fatalf("problems = %+v; want util.go's alone", report.Problems)
	}
}

func TestAPassReviewsSinceItsManifestsChangedSetUnlessWidened(t *testing.T) {
	t.Parallel()
	changed := []ReviewChangedFiles{{PR: 7, Files: []ReviewChangedFile{{Path: "login.go", Reason: ReviewChangedPatch}}}}
	two := 1
	manifest := func(m ReviewPassManifest) *string {
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		return &s
	}
	pass := store.HandoffReviewPass{Pass: 2, BaselinePass: &two,
		Manifest: manifest(ReviewPassManifest{Baseline: ReviewManifestBaseline{Pass: 1, Module: "fingerprints", Changed: changed}})}
	if since, _ := reviewedSince(pass, nil); !reflect.DeepEqual(since, ReviewBaseline{Pass: 1, Changed: changed}) {
		t.Fatalf("since = %+v", since)
	}
	pass.Manifest = manifest(ReviewPassManifest{Baseline: ReviewManifestBaseline{Pass: 1, Module: "fingerprints", Changed: changed},
		Widening: ReviewManifestWidening{Full: true, Reasons: []ReviewManifestReason{{Module: "base-moved", Reason: "r"}}}})
	if since, w := reviewedSince(pass, nil); !reflect.DeepEqual(since, ReviewBaseline{}) || !w.Full {
		t.Fatalf("widened: since = %+v, %+v", since, w)
	}
}
