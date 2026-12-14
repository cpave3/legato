package service

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// fakeSubmissionCheckout is a checkout for Submission rules: the files at
// every commit, and what changed between any two.
type fakeSubmissionCheckout struct {
	ReviewCheckout
	lines   map[string]int
	changed map[string][][2]int
}

func (c fakeSubmissionCheckout) Lines(_ context.Context, _, _, path string) (int, bool, error) {
	n, ok := c.lines[path]
	return n, ok, nil
}

func (c fakeSubmissionCheckout) Changed(context.Context, string, string, string) (map[string][][2]int, error) {
	return c.changed, nil
}

// fakeSubmissionDiffs is every pull request's own diff.
type fakeSubmissionDiffs map[string][][2]int

func (d fakeSubmissionDiffs) PullDiff(context.Context, string, int) (map[string][][2]int, error) {
	return d, nil
}

// submissionFixture is pass 2 of a loop on #7, whose pass 1 was posted: a
// blocking finding outside what changed, and one placed past a file's end.
func submissionFixture() ReviewSubmissionInput {
	layers := []store.HandoffReviewPR{{Number: 7, Repo: "acme/widgets", HeadSHA: "bbb222"}}
	return ReviewSubmissionInput{
		ReviewStageInput: ReviewStageInput{
			Loop: ReviewLoop{TaskID: "loop-1", Repo: "acme/widgets"}, Pass: 2, Layers: layers, Dir: "/checkout",
			Checkout: fakeSubmissionCheckout{lines: map[string]int{"login.go": 40}, changed: map[string][][2]int{"login.go": {{18, 24}}}},
		},
		Record:         store.HandoffReviewPass{TaskID: "loop-1", Pass: 2, Checkout: "/checkout"},
		Baseline:       ReviewBaseline{Pass: 1},
		BaselineLayers: []store.HandoffReviewPR{{Number: 7, Repo: "acme/widgets", HeadSHA: "aaa111"}},
		Diffs:          fakeSubmissionDiffs{"login.go": {{10, 30}}},
		Submission: ReviewSubmission{Summary: "Two bugs.", Findings: []SubmittedFinding{
			{PR: 7, Severity: SeverityBlocking, Title: "Outside", Body: "x", FailureScenario: "y", Place: &ReviewPlace{Path: "login.go", Line: 3}},
			{PR: 7, Severity: SeverityBlocking, Title: "Past the end", Body: "x", FailureScenario: "y", Place: &ReviewPlace{Path: "login.go", Line: 400}},
		}},
	}
}

func legatoV1SubmissionRules(t *testing.T) []ReviewSubmissionRule {
	t.Helper()
	preset, err := BuiltinReviewModules().Resolve(LegatoV1ReviewPreset())
	if err != nil {
		t.Fatal(err)
	}
	rules, err := reviewSubmissionRulesOf(preset)
	if err != nil {
		t.Fatal(err)
	}
	return rules
}

func TestPlacementMarksAFindingItCannotPlace(t *testing.T) {
	t.Parallel()
	report, err := submissionPlacement{}.Check(context.Background(), submissionFixture())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(report.Unplaced, []int{1}) || len(report.Problems) != 1 || !strings.Contains(report.Problems[0].Text, "not 400") {
		t.Fatalf("report = %+v", report)
	}
}

func TestSinceLastPassLeavesTheFindingsItIsToldAreUnplaced(t *testing.T) {
	t.Parallel()
	in := submissionFixture()
	alone, err := submissionSinceLastPass{}.Check(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if len(alone.Problems) != 2 {
		t.Fatalf("with nothing unplaced, problems = %q; want both findings", alone.Problems)
	}
	in.Unplaced = map[int]bool{1: true}
	told, err := submissionSinceLastPass{}.Check(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if len(told.Problems) != 1 || !strings.HasPrefix(told.Problems[0].Text, "findings[0]:") {
		t.Fatalf("problems = %q; want findings[0] alone", told.Problems)
	}
}

func TestLegatoV1sRulesPassPlacementsMarksOnToSinceLastPass(t *testing.T) {
	t.Parallel()
	problems, err := runReviewSubmissionRules(context.Background(), legatoV1SubmissionRules(t), submissionFixture())
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) != 2 || !strings.Contains(problems[0], "findings[1]: login.go has 40 lines") || !strings.HasPrefix(problems[1], "findings[0]: pass 2 reviews") {
		t.Fatalf("problems = %q", problems)
	}
}

func TestSinceLastPassHoldsNothingWithoutABaseline(t *testing.T) {
	t.Parallel()
	in := submissionFixture()
	in.Baseline, in.BaselineLayers = ReviewBaseline{}, nil
	report, err := submissionSinceLastPass{}.Check(context.Background(), in)
	if err != nil || len(report.Problems) != 0 {
		t.Fatalf("report = %+v, %v", report, err)
	}
}

func TestTheDeterminismHarnessRunsLegatoV1sSubmissionRules(t *testing.T) {
	t.Parallel()
	ran := checkReviewModulesDeterministic(t, BuiltinReviewModules().Modules(), reviewDeterminismFixture())
	held := map[string]bool{}
	for _, ref := range ran {
		if ref.Stage == ReviewSubmissionRulesStage {
			held[ref.Name] = true
		}
	}
	for _, name := range legatoV1Stages[ReviewSubmissionRulesStage] {
		if !held[name] {
			t.Errorf("the harness did not run submission-rules/%s", name)
		}
	}
}
