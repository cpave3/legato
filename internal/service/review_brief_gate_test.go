package service

import (
	"context"
	"errors"
	"strings"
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

// Ask sends the question to the task's agent through the tour's Q&A,
// tagged as a review question, and keeps it with the item it is about.
func TestAskingAboutABriefItemGoesToTheAuthorThroughTheTour(t *testing.T) {
	f := newReviewFixture(t)
	ctx := context.Background()
	writeRepoFile(t, f.repo, "a.go", "package a\n")
	gitCommitAll(t, f.repo, "add a")
	if err := f.svc.Sync(ctx, f.tourID); err != nil {
		t.Fatal(err)
	}
	if err := f.tmux.Spawn("legato-task-1", f.repo, 80, 24); err != nil {
		t.Fatal(err)
	}
	if err := f.store.InsertAgentSession(ctx, store.AgentSession{TaskID: "task-1", TmuxSession: "legato-task-1", Command: "chimera", Status: "running", StartedAt: "2026-01-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	brief, err := f.store.InsertReviewBrief(ctx, store.ReviewBrief{LoopID: "rl-1", RunID: "wr-1", AttemptID: "a-1", HostTask: "host", TaskID: "task-1", State: store.ReviewBriefBriefing})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.ReplaceReviewBriefItems(ctx, brief.ID, []store.ReviewBriefItem{{ID: "bi-1", Key: "k", Kind: BriefKindDecision, Severity: "low", Title: "Closed loops", Change: BriefChangeNew}}, false, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.SetBriefItemOutcome(ctx, brief.ID, "bi-1", BriefAsked, ""); !errors.Is(err, ErrBriefOutcome) {
		t.Fatalf("a question with no text: %v", err)
	}
	view, err := f.svc.SetBriefItemOutcome(ctx, brief.ID, "bi-1", BriefAsked, "Why may a closed loop take one?")
	if err != nil || view.Items[0].Outcome != BriefAsked {
		t.Fatalf("ask: %+v, %v", view, err)
	}
	lines := f.tmux.sentLines["legato-task-1"]
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "[legato review] Question on the review brief's item \"Closed loops\"") ||
		!strings.Contains(lines[0], "Why may a closed loop take one?") || !strings.Contains(lines[0], "legato review answer ") {
		t.Fatalf("sent %q", lines)
	}
	msgs, _ := f.store.ListReviewMessages(ctx, f.tourID)
	if len(msgs) != 1 || msgs[0].BriefItemID != "bi-1" || msgs[0].Kind != "question" || msgs[0].DeliveredAt == nil {
		t.Fatalf("messages %+v", msgs)
	}
	// The author answers with the command it was given: the answer is
	// about the same item, so the Brief view shows it beside the item.
	if err := f.svc.Answer(ctx, f.tourID, msgs[0].StepID, "Closed loops keep their record."); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Answer(ctx, f.tourID, msgs[0].StepID, "Closed loops keep their whole record."); err != nil {
		t.Fatal(err)
	}
	msgs, _ = f.store.ListReviewMessages(ctx, f.tourID)
	if len(msgs) != 2 || msgs[1].Kind != "answer" || msgs[1].BriefItemID != "bi-1" || msgs[1].Body != "Closed loops keep their whole record." {
		t.Fatalf("messages after the answer %+v", msgs)
	}
}
