package service

import (
	"context"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

func TestABriefSaysHowManyThingsNeedTheOperator(t *testing.T) {
	for _, tc := range []struct {
		numbers []int
		count   int
		want    string
	}{
		{[]int{12}, 0, "PR #12: nothing needs you"},
		{[]int{12}, 1, "PR #12: 1 thing needs you"},
		{[]int{12}, 3, "PR #12: 3 things need you"},
		{[]int{21, 22, 23}, 2, "PRs #21–#23: 2 things need you"},
	} {
		if got := briefNeedTitle(tc.numbers, tc.count); got != tc.want {
			t.Errorf("%v %d: %q, want %q", tc.numbers, tc.count, got, tc.want)
		}
	}
}

func TestEveryItemStillThereWithoutAnAcknowledgementOrFlagHoldsTheGate(t *testing.T) {
	items := []store.ReviewBriefItem{
		{Change: BriefChangeNew},
		{Change: BriefChangeChanged, Outcome: BriefAsked},
		{Change: BriefChangeNew, Outcome: BriefAcknowledged},
		{Change: BriefChangeChanged, Outcome: BriefFlagged},
		{Change: BriefChangeUnchanged, Outcome: BriefAcknowledged},
		{Change: BriefChangeUnchanged},
		{Change: BriefChangeUnchanged, Outcome: BriefAsked},
		{Change: BriefChangeResolved},
	}
	// The new one, the changed one asked about, and the two unchanged ones
	// no acknowledgement came over for (one asked about before).
	if got := briefPending(items); got != 4 {
		t.Fatalf("pending %d, want 4", got)
	}
}

// A merge wait on a pull request whose loop gates at merge says what its
// brief asks; a loop that only writes its brief (gate none) changes
// nothing.
func TestAMergeWaitNamesWhatTheBriefAsks(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		gate string
		want string
	}{
		{HumanGateMerge, "PR #12: 2 things need you"},
		{HumanGateNone, "Review and merge PR #12"},
	} {
		t.Run(tc.gate, func(t *testing.T) {
			db := newServiceTestStore(t)
			createTask(t, db, "host-1")
			loop, _, err := db.OpenReviewLoop(ctx, store.ReviewLoopOpen{Loop: store.ReviewLoop{OwnerKind: store.ReviewLoopOwnerRun, RunID: "wr-1", StepPath: "review/open",
				AttemptID: "a-1", HostTask: "host-1", Repo: "acme/widget", Scope: "stack", Brief: true, HumanGate: tc.gate}, PRs: []store.ReviewLoopPR{{Number: 12, Branch: "b", Base: "main"}}})
			if err != nil {
				t.Fatal(err)
			}
			brief, err := db.InsertReviewBrief(ctx, store.ReviewBrief{LoopID: loop.ID, RunID: "wr-1", AttemptID: "a-2", HostTask: "host-1", State: store.ReviewBriefBriefing})
			if err != nil {
				t.Fatal(err)
			}
			if err := db.ReplaceReviewBriefItems(ctx, brief.ID, []store.ReviewBriefItem{{Key: "a", Kind: BriefKindDecision, Severity: "low", Change: BriefChangeNew},
				{Key: "b", Kind: BriefKindDecision, Severity: "low", Change: BriefChangeNew}, {Key: "c", Kind: BriefKindDecision, Severity: "low", Change: BriefChangeNew, Outcome: BriefAcknowledged}}, false, ""); err != nil {
				t.Fatal(err)
			}
			s := &WorkflowService{store: db}
			wait := MergeWait{Repo: "acme/widget", Number: 12}
			s.addMergeBrief(ctx, &wait)
			if wait.Title() != tc.want {
				t.Fatalf("title %q, want %q (%+v)", wait.Title(), tc.want, wait)
			}
			if tc.gate == HumanGateMerge && (wait.BriefID != brief.ID || wait.BriefCount != 2) {
				t.Fatalf("merge wait %+v", wait)
			}
		})
	}
}
