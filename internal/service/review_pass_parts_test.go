package service

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

func TestAPassOfOnePartKeepsTheReviewerSlotAndPartsAreNumbered(t *testing.T) {
	t.Parallel()
	if got := reviewPartSlot(1, 1); got != SlotReviewer {
		t.Fatalf("one part's slot = %q", got)
	}
	if got := reviewPartSlot(2, 3); got != "reviewer-2" {
		t.Fatalf("part 2 of 3's slot = %q", got)
	}
	for slot, want := range map[string]bool{"reviewer": true, "reviewer-1": true, "reviewer-12": true, "reviewer-": false, "reviewer-x": false, "reviewer-0": false, "reviewer-01": false, "reviewer-+1": false, "reviewer-1x": false, "briefer": false, "": false} {
		if IsReviewerSlot(slot) != want {
			t.Errorf("IsReviewerSlot(%q) = %v", slot, !want)
		}
	}
}

func TestAnEarlierFindingIsRuledByThePartWhoseGroupHoldsItsPath(t *testing.T) {
	t.Parallel()
	groups := []ReviewGroup{
		{Name: "api", PRs: []int{12}, Files: []string{"api/a.go"}},
		{Name: "web", PRs: []int{12}, Files: []string{"web/b.ts"}},
		{Name: "other", PRs: []int{13}},
	}
	for _, c := range []struct {
		f    store.HandoffReviewFinding
		want int
	}{
		{store.HandoffReviewFinding{PR: 12, Path: "web/b.ts"}, 1},
		{store.HandoffReviewFinding{PR: 12, Path: "api/a.go"}, 0},
		{store.HandoffReviewFinding{PR: 13, Path: "x.go"}, 2},
		// No group holds the path: the first part of its pull request.
		{store.HandoffReviewFinding{PR: 12, Path: "gone.go"}, 0},
		{store.HandoffReviewFinding{PR: 12}, 0},
		// A pull request no part has: the first part.
		{store.HandoffReviewFinding{PR: 99, Path: "x"}, 0},
	} {
		if got := reviewPartOwner(groups, c.f.PR, c.f.Path); got != c.want {
			t.Errorf("%d %q: part %d, want %d", c.f.PR, c.f.Path, got, c.want)
		}
	}
}

func TestPartsSubmissionsMergeInPartOrderWithSummariesUnderGroupHeadings(t *testing.T) {
	t.Parallel()
	groups := []ReviewGroup{{Name: "api"}, {Name: "web"}, {Name: "docs"}}
	subs := []ReviewSubmission{
		{Summary: "API fine.", Findings: []SubmittedFinding{{PR: 12, Severity: SeverityNit, Title: "a"}}, Rulings: []SubmittedRuling{{Finding: "f1", Status: "resolved"}}},
		{Summary: " Web has a bug. ", Findings: []SubmittedFinding{{PR: 12, Severity: SeverityBlocking, Title: "b"}}},
		{},
	}
	got := mergeReviewParts(groups, subs)
	want := ReviewSubmission{
		Summary:  "### api\n\nAPI fine.\n\n### web\n\nWeb has a bug.",
		Findings: []SubmittedFinding{subs[0].Findings[0], subs[1].Findings[0]},
		Rulings:  subs[0].Rulings,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("merged %+v\nwant %+v", got, want)
	}
}

func TestEachPartIsBriefedOnItsOwnPullRequestsAndEarlierFindings(t *testing.T) {
	t.Parallel()
	groups := []ReviewGroup{{Name: "a", PRs: []int{12}}, {Name: "b", PRs: []int{13}}}
	earlier := ReviewEarlier{
		Heads:    []store.HandoffReviewPR{{Number: 12}, {Number: 13}},
		Comments: []store.HandoffReviewItem{{PR: 12, ID: "c12"}, {PR: 13, ID: "c13"}, {ID: "loop"}},
		Open:     []ReviewOpenFinding{{HandoffReviewFinding: store.HandoffReviewFinding{ID: "f12", PR: 12}}, {HandoffReviewFinding: store.HandoffReviewFinding{ID: "f13", PR: 13}}},
	}
	got := partEarlier(earlier, groups, 1)
	if len(got.Heads) != 1 || got.Heads[0].Number != 13 || len(got.Open) != 1 || got.Open[0].ID != "f13" {
		t.Fatalf("part b's earlier: %+v", got)
	}
	if len(got.Comments) != 2 || got.Comments[0].ID != "c13" || got.Comments[1].ID != "loop" {
		t.Fatalf("part b's comments: %+v", got.Comments)
	}
	layers := groupLayers(twoLayers, groups[0])
	if len(layers) != 1 || layers[0].Number != 12 {
		t.Fatalf("part a's layers: %+v", layers)
	}
}

func TestAPartitionOfTwoGroupsPlansTwoParts(t *testing.T) {
	t.Parallel()
	preset, err := legatoV1(t).runFrom(registryWith(t, ReviewPartitionStage, "one-reviewer", twoGroups{}))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := planReviewPass(context.Background(), preset, ReviewWideningInput{ReviewStageInput: ReviewStageInput{Layers: twoLayers}, Baseline: ReviewBaseline{}})
	if err != nil {
		t.Fatal(err)
	}
	want := []ReviewGroup{{Name: "a", PRs: []int{12}}, {Name: "b", PRs: []int{13}}}
	if !reflect.DeepEqual(plan.Groups, want) {
		t.Fatalf("groups = %+v", plan.Groups)
	}
}

// partitionOf is a Partition that gives the groups it holds.
type partitionOf []ReviewGroup

func (p partitionOf) Partition(context.Context, ReviewPartitionInput) (ReviewPartition, error) {
	return ReviewPartition{Groups: p}, nil
}

func TestAPartitionIsRefusedWhenItsGroupsCannotBeReviewed(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		groups partitionOf
		why    string
	}{
		"none":        {partitionOf{}, "split the pass into no groups"},
		"no pr":       {partitionOf{{Name: "a", PRs: []int{12}}, {Name: "b"}}, `group "b" naming no pull request`},
		"not a layer": {partitionOf{{Name: "a", PRs: []int{12}}, {Name: "b", PRs: []int{99}}}, `group "b" naming #99`},
		"same name":   {partitionOf{{Name: "a", PRs: []int{12}}, {Name: "a", PRs: []int{13}}}, `two groups named "a"`},
		"pr left out": {partitionOf{{Name: "a", PRs: []int{12}}, {Name: "b", PRs: []int{12}}}, "no group holds #13"},
	} {
		preset, err := legatoV1(t).runFrom(registryWith(t, ReviewPartitionStage, "one-reviewer", c.groups))
		if err != nil {
			t.Fatal(err)
		}
		_, err = planReviewPass(context.Background(), preset, ReviewWideningInput{ReviewStageInput: ReviewStageInput{Layers: twoLayers}, Baseline: ReviewBaseline{}})
		var refused *ReviewPartitionError
		if !errors.As(err, &refused) || !strings.Contains(err.Error(), c.why) {
			t.Errorf("%s: err = %v, want %q", name, err, c.why)
		}
	}
}
