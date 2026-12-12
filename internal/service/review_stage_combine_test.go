package service

import (
	"context"
	"reflect"
	"testing"
)

func TestTheFirstSkipModuleThatSkipsWins(t *testing.T) {
	t.Parallel()
	got := combineReviewSkips([]ReviewSkipDecision{
		{Rebases: map[int]RebaseComparison{1: {Why: "first"}}},
		{Skip: true, Reason: "rebase only", Rebases: map[int]RebaseComparison{2: {Same: true}}},
		{Skip: true, Reason: "later"},
	})
	if !got.Skip || got.Reason != "rebase only" || len(got.Rebases) != 1 || !got.Rebases[2].Same {
		t.Fatalf("got %+v", got)
	}
	none := combineReviewSkips([]ReviewSkipDecision{
		{Rebases: map[int]RebaseComparison{1: {Why: "first"}}},
		{Rebases: map[int]RebaseComparison{1: {Why: "second"}, 2: {Why: "other"}}},
	})
	if none.Skip || none.Rebases[1].Why != "first" || none.Rebases[2].Why != "other" {
		t.Fatalf("none skips: %+v", none)
	}
	if empty := combineReviewSkips(nil); empty.Skip {
		t.Fatal("no module skipped")
	}
}

func TestAPassIsFullWhenAnyWideningModuleWidensIt(t *testing.T) {
	t.Parallel()
	if got := combineReviewWidenings([]ReviewWidening{{}, {}}); got.Full {
		t.Fatal("full with none widening")
	}
	got := combineReviewWidenings([]ReviewWidening{{Full: true, Reason: "config changed"}, {}, {Full: true, Reason: "base moved"}})
	if !got.Full || got.Reason != "config changed; base moved" {
		t.Fatalf("got %+v", got)
	}
}

func TestFileAnnotationsAreUnionedAndReviewBeatsSkim(t *testing.T) {
	t.Parallel()
	got := combineReviewFileAnnotations([]ReviewFileAnnotations{
		{"a.go": {"skim", "generated"}, "b.go": {"skim"}},
		{"a.go": {"review", "generated"}, "c.go": {"tests"}},
	})
	want := ReviewFileAnnotations{"a.go": {"generated", "review"}, "b.go": {"skim"}, "c.go": {"tests"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestPromptSectionsAreJoinedInOrder(t *testing.T) {
	t.Parallel()
	if got := combineReviewPromptSections([]string{"# Pass\n\n", "", "Role.\n"}); got != "# Pass\n\nRole.\n" {
		t.Fatalf("got %q", got)
	}
}

func TestEverySubmissionRulesProblemsAreKeptInOrder(t *testing.T) {
	t.Parallel()
	got := combineReviewSubmissionProblems([][]string{{"summary is empty"}, nil, {"a", "b"}})
	if !reflect.DeepEqual(got, []string{"summary is empty", "a", "b"}) {
		t.Fatalf("got %v", got)
	}
}

// suffixFindings is a Finding post-processor that adds its mark to every
// finding's title.
type suffixFindings string

func (s suffixFindings) Process(_ context.Context, in ReviewFindingsInput) ([]SubmittedFinding, error) {
	out := make([]SubmittedFinding, len(in.Findings))
	for i, f := range in.Findings {
		f.Title += string(s)
		out[i] = f
	}
	return out, nil
}

func TestFindingPostProcessorsRunInOrderEachOnTheLastOnesFindings(t *testing.T) {
	t.Parallel()
	in := ReviewFindingsInput{Findings: []SubmittedFinding{{Title: "t"}}}
	got, err := runReviewFindingPostProcessors(context.Background(), []ReviewFindingPostProcessor{suffixFindings("1"), suffixFindings("2")}, in)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Title != "t12" || in.Findings[0].Title != "t" {
		t.Fatalf("got %+v, in %+v", got, in.Findings)
	}
}
