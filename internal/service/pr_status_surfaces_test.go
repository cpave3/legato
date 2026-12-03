package service

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/github"
	"github.com/cpave3/legato/internal/engine/store"
)

// The #2202 pull request: every check passes but a pending E2E, and the
// base's ruleset wants a review the approval given does not satisfy.
func pull2202(t *testing.T) github.Pull {
	return pullFixture(t, map[string]string{"checks": ghRun("go", "SUCCESS", 1, true) + "," + ghRun("Native Playwright E2E", "", 2, false),
		"mergeStateStatus": `"BLOCKED"`, "baseRef": oneApprovalRule,
		"latestOpinionatedReviews": `{"nodes":[{"state":"APPROVED","authorCanPushToRepository":false,"commit":{"oid":"head1"}}]}`})
}

const verdict2202 = "Checks running (Native Playwright E2E) · Blocked: needs a required review"

// One fixture, every surface in the service: the board's list, the task
// panel (detail, its single PR field, its branches), the context an agent
// reads, Attention and a run waiting for the merge say the same of one pull
// request, read once from GitHub by PR tracking. The Reeve's watch says
// nothing of one: its work item is told of (LEG-748).
func TestEverySurfaceSaysTheSameOfAPullRequest(t *testing.T) {
	t.Parallel()
	gh := &mockGitHub{
		prByNumber: map[int]*github.PRStatus{2202: {HasPR: true, Number: 2202, State: "OPEN", HeadBranch: "atd-6", HeadSHA: "head1", BaseBranch: "main", URL: "https://github.com/acme/widget/pull/2202"}},
		pulls:      map[int]github.Pull{2202: pull2202(t)},
	}
	db := newTestPRStore(t)
	bus := events.New()
	svc := newTestPRTrackingService(t, db, bus, gh, time.Minute, time.Minute)
	ctx := context.Background()
	createPRTask(t, db, "task-1")
	if err := svc.LinkPR(ctx, "task-1", "acme", "widget", 2202); err != nil {
		t.Fatal(err)
	}

	same := func(surface string, got PRStatusView) {
		t.Helper()
		if got.Text() != verdict2202 || got.State != PRRunning || got.ReadAt == "" {
			t.Errorf("%s says %q (%s, read %q), want %q", surface, got.Text(), got.State, got.ReadAt, verdict2202)
		}
	}
	board := NewBoardService(db, nil)
	prs, err := board.(PullRequestLister).ListPullRequests(ctx, []string{"task-1"})
	if err != nil {
		t.Fatal(err)
	}
	same("the board", prs["task-1"][0].Status)
	card, err := board.GetCard(ctx, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	same("the task panel", card.PullRequests[0].Status)
	same("the task's branches", card.Branches[0].PR.Status)
	same("the single PR field", card.PRMeta.Status)
	if card.PullRequests[0].CheckStatus != "pending" {
		t.Errorf("check_status %q", card.PullRequests[0].CheckStatus)
	}
	if item, err := workOn(t, db).Show(ctx, "task-1"); err != nil || len(item.PRs) != 1 {
		t.Errorf("Mission Control has %+v, %v", item, err)
	} else {
		same("Mission Control", item.PRs[0].Status)
	}
	status := prStatuses(ctx, db, "Acme/Widget", []int{2202})[2202]
	view := status.View()
	same("a loop's layer", runLayer("acme/widget", store.ReviewLoopPR{Number: 2202}, &status).Status)
	if reason := (MergeWait{Number: 2202, Status: &view}).Reason(); reason != verdict2202 {
		t.Errorf("a run waiting for the merge says %q", reason)
	}
}

// A refresh anywhere is one everywhere: what the steward's watch reads is
// what the board shows next, and an older read that comes back late changes
// nothing.
func TestARefreshAnywhereIsOneEverywhere(t *testing.T) {
	t.Parallel()
	db := newTestPRStore(t)
	trackPR(t, db, "task-1", 7, PRWatch{Checks: goPending})
	bus := events.New()
	updated := bus.Subscribe(events.EventPRStatusUpdated)
	at := time.Now().Add(time.Minute)
	read := PRWatch{Number: 7, State: "open", HeadSHA: "head-7", HeadBranch: "legato/7", Mergeable: githubMergeable, MergeState: "CLEAN", Checks: goPassing}
	recordPRStatuses(context.Background(), db, bus, "Acme/Widget", at, []PRWatch{read})
	select {
	case <-updated:
	case <-time.After(time.Second):
		t.Fatal("no event for a status that changed")
	}
	late := read
	late.Checks = goFailing
	recordPRStatuses(context.Background(), db, bus, "acme/widget", at.Add(-time.Second), []PRWatch{late})
	prs, err := NewBoardService(db, nil).(PullRequestLister).ListPullRequests(context.Background(), []string{"task-1"})
	if err != nil || prs["task-1"][0].Status.State != PRReady {
		t.Fatalf("the board says %+v, %v", prs["task-1"], err)
	}
}

// A push says nothing of CI until the new head is read; the read that finds
// it is the one kept.
func TestAPushInvalidatesAPullRequestsStatus(t *testing.T) {
	t.Parallel()
	db := newTestPRStore(t)
	ctx := context.Background()
	trackPR(t, db, "task-1", 7, PRWatch{Checks: goFailing})
	state := func() PRStatusView {
		t.Helper()
		prs, err := NewBoardService(db, nil).(PullRequestLister).ListPullRequests(ctx, []string{"task-1"})
		if err != nil {
			t.Fatal(err)
		}
		return prs["task-1"][0].Status
	}
	InvalidatePRStatuses(ctx, db, nil, GitPush{Repo: "acme/widget", Refs: []string{"refs/heads/legato/7"}})
	if got := state(); got.State != PRUnread || got.Checks != "" || len(got.Failing) != 0 {
		t.Fatalf("after the push: %+v", got)
	}
	recordPRStatuses(ctx, db, nil, "acme/widget", time.Now().Add(time.Second), []PRWatch{{Number: 7, State: "open", HeadSHA: "pushed", HeadBranch: "legato/7",
		Mergeable: githubMergeable, MergeState: "CLEAN", Checks: goPassing}})
	if got := state(); got.State != PRReady || got.Head != "pushed" {
		t.Fatalf("after the read: %+v", got)
	}
}

// A conflict stands while GitHub works out again whether it does. Ready
// does not: a pull request that was ready is rechecking (LEG-780), which is
// not ready, so nothing merges it or counts it ready until GitHub settles
// again, but it no longer flips to "GitHub is working out if it merges"
// each time one of the readers catches GitHub recomputing.
func TestAConflictStandsWhileGitHubWorksItOut(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ first, want string }{"conflict": {githubConflicting, PRConflicts}, "mergeable": {githubMergeable, PRRechecking}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			db := newTestPRStore(t)
			trackPR(t, db, "task-1", 7, PRWatch{Mergeable: c.first, MergeState: "CLEAN", Checks: goPassing})
			recordPRStatuses(context.Background(), db, nil, "acme/widget", time.Now().Add(time.Second), []PRWatch{{Number: 7, State: "open", HeadSHA: "head-7",
				HeadBranch: "legato/7", Mergeable: githubMergeUnknown, MergeState: githubMergeUnknown, Checks: goPassing}})
			status := prStatuses(context.Background(), db, "acme/widget", []int{7})[7]
			if got := status.Verdict(); got.State != c.want || !status.Unsettled() {
				t.Fatalf("%+v, unsettled %v", got, status.Unsettled())
			}
		})
	}
	t.Run("pushed", func(t *testing.T) {
		t.Parallel()
		// A new head is a new question: nothing of the old answer stands.
		db := newTestPRStore(t)
		trackPR(t, db, "task-1", 7, PRWatch{Mergeable: githubMergeable, MergeState: "CLEAN", Checks: goPassing})
		recordPRStatuses(context.Background(), db, nil, "acme/widget", time.Now().Add(time.Second), []PRWatch{{Number: 7, State: "open", HeadSHA: "head-8",
			HeadBranch: "legato/7", Mergeable: githubMergeUnknown, MergeState: githubMergeUnknown, Checks: goPassing}})
		if got := prStatuses(context.Background(), db, "acme/widget", []int{7})[7].Verdict(); got.State != PRUnknown {
			t.Fatalf("%+v, want unknown on a new head", got)
		}
	})
}

// PR tracking reads again what is not settled, between its polls, and what
// was never read.
func TestUnsettledPullRequestsAreReadAgainBetweenPolls(t *testing.T) {
	t.Parallel()
	gh := &mockGitHub{pulls: map[int]github.Pull{
		7: pullFixture(t, map[string]string{"number": "7", "headRefName": `"legato/7"`, "checks": ghRun("go", "SUCCESS", 1, false)}),
		8: pullFixture(t, map[string]string{"number": "8", "headRefName": `"legato/8"`, "checks": ghRun("go", "SUCCESS", 1, false)}),
	}}
	db := newTestPRStore(t)
	svc := newTestPRTrackingService(t, db, events.New(), gh, time.Hour, time.Hour).(*prTrackingService)
	ctx := context.Background()
	trackPR(t, db, "task-1", 7, PRWatch{Checks: goPending})
	if _, err := AddTaskBranches(ctx, db, "task-1", "acme/widget", []string{"legato/8"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetTaskBranchPR(ctx, "task-1", "acme/widget", "legato/8", &store.PRMeta{PRNumber: 8, State: "OPEN"}); err != nil {
		t.Fatal(err)
	}
	svc.refreshDueStatuses(ctx, time.Now().Add(2*time.Minute))
	statuses := prStatuses(ctx, db, "acme/widget", []int{7, 8})
	if statuses[7].Verdict().State != PRReady || statuses[8].Verdict().State != PRReady {
		t.Fatalf("%+v", statuses)
	}
}

// A read GitHub refuses leaves what was read, with when.
func TestAFailedReadKeepsTheLast(t *testing.T) {
	t.Parallel()
	gh := &mockGitHub{readErr: errors.New("GitHub is down"),
		prByNumber: map[int]*github.PRStatus{7: {HasPR: true, Number: 7, State: "OPEN", HeadBranch: "legato/7", HeadSHA: "head-7"}}}
	db := newTestPRStore(t)
	svc := newTestPRTrackingService(t, db, events.New(), gh, time.Hour, time.Hour).(*prTrackingService)
	trackPR(t, db, "task-1", 7, PRWatch{Checks: goFailing})
	before := prStatuses(context.Background(), db, "acme/widget", []int{7})[7]
	if err := svc.RefreshPR(context.Background(), "task-1"); err == nil {
		t.Fatal("the failed read was not reported")
	}
	after := prStatuses(context.Background(), db, "acme/widget", []int{7})[7]
	if after.Verdict().State != PRFailing || !after.ReadAt.Equal(before.ReadAt) {
		t.Fatalf("%+v, was %+v", after, before)
	}
}

// A commit its pull request's base has is every fresh clone's, and links no
// task to that pull request; the task's own branch still does, and a link
// made that way before goes (#493: its branch was pushed to main's head).
func TestAPullRequestIsNotLinkedByACommitItsBaseHas(t *testing.T) {
	t.Parallel()
	gh := newFakeGitHub(t)
	gh.onBase = map[string]bool{"mainhead": true}
	gh.set("acme/widget", fakePR{Number: 493, Head: "legato/leg-697", SHA: "mainhead", State: "closed"})
	db, svc, _ := newBranchTracking(t, gh)
	ctx := context.Background()
	createPRTask(t, db, "task-1")
	if err := db.SetCodeContext(ctx, "task-1", &store.CodeContext{Repo: "acme/widget", Branch: "legato/task-1", HeadSHA: "mainhead", BaseBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.PollAll(ctx); err != nil {
		t.Fatal(err)
	}
	if got := prList(t, svc, "task-1"); len(got) != 1 || got[0] != "legato/task-1" {
		t.Fatalf("linked %v", got)
	}

	// A link made before this was checked goes at the next refresh.
	if _, err := db.TrackTaskBranches(ctx, "task-1", []store.BranchRef{{Repo: "acme/widget", Branch: "legato/leg-697"}}, BranchSourceDiscovered); err != nil {
		t.Fatal(err)
	}
	if err := db.SetTaskBranchPR(ctx, "task-1", "acme/widget", "legato/leg-697", &store.PRMeta{PRNumber: 493, State: "CLOSED", MatchMethod: "commit", Head: "mainhead", Base: "main"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.PollAll(ctx); err != nil {
		t.Fatal(err)
	}
	if got := prList(t, svc, "task-1"); len(got) != 1 || got[0] != "legato/task-1" {
		t.Fatalf("still linked %v", got)
	}

	// A pull request whose head is its own commit is still found by it.
	gh.set("acme/widget", fakePR{Number: 493, Head: "legato/leg-697", SHA: "mainhead", State: "closed"}, fakePR{Number: 500, Head: "legato/renamed", SHA: "own"})
	if err := db.SetCodeContext(ctx, "task-1", &store.CodeContext{Repo: "acme/widget", Branch: "legato/task-1", HeadSHA: "own", BaseBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.PollAll(ctx); err != nil {
		t.Fatal(err)
	}
	if got := prList(t, svc, "task-1"); len(got) != 2 || got[1] != "legato/renamed:#500" {
		t.Fatalf("by its own commit: %v", got)
	}
}

// commitLinkedTask is a task whose one pull request was linked by a commit
// its base has, as a poll before LEG-725 left it: its branch and its single
// PR field both name it.
func commitLinkedTask(t *testing.T, gh *fakeGitHub, pr fakePR) (*store.Store, *prTrackingService) {
	t.Helper()
	gh.onBase = map[string]bool{"mainhead": true}
	gh.set("acme/widget", pr)
	db, svc, _ := newBranchTracking(t, gh)
	ctx := context.Background()
	createPRTask(t, db, "task-1")
	if err := db.SetCodeContext(ctx, "task-1", &store.CodeContext{Repo: "acme/widget", Branch: "legato/task-1", HeadSHA: "mainhead", BaseBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.TrackTaskBranches(ctx, "task-1", []store.BranchRef{{Repo: "acme/widget", Branch: pr.Head}}, BranchSourceDiscovered); err != nil {
		t.Fatal(err)
	}
	meta := &store.PRMeta{PRNumber: pr.Number, State: "OPEN", MatchMethod: "commit", Head: "mainhead", Base: "main", SyncOutcome: "linked"}
	if err := db.SetTaskBranchPR(ctx, "task-1", "acme/widget", pr.Head, meta); err != nil {
		t.Fatal(err)
	}
	svc.writeSummary(ctx, "task-1", "", "")
	return db, svc
}

// Dropping a wrong link drops the single PR field too: the card does not
// fall back to it, and no refresh links it again.
func TestDroppingAWrongLinkLeavesNothingOnTheCard(t *testing.T) {
	t.Parallel()
	db, svc := commitLinkedTask(t, newFakeGitHub(t), fakePR{Number: 493, Head: "legato/leg-697", SHA: "mainhead", State: "closed"})
	for range 2 {
		if err := svc.PollAll(context.Background()); err != nil {
			t.Fatal(err)
		}
		card, err := NewBoardService(db, nil).GetCard(context.Background(), "task-1")
		if err != nil {
			t.Fatal(err)
		}
		if len(card.PullRequests) != 0 || (card.PRMeta != nil && card.PRMeta.PRNumber != 0) {
			t.Fatalf("still on the card: %+v, %+v", card.PullRequests, card.PRMeta)
		}
	}
}

// A pull request merged since the last poll has its commit on its base
// because it merged: its link stays, and the card says Merged.
func TestAPullRequestMergedSinceTheLastPollKeepsItsLink(t *testing.T) {
	t.Parallel()
	db, svc := commitLinkedTask(t, newFakeGitHub(t), fakePR{Number: 500, Head: "legato/renamed", SHA: "mainhead", State: "closed", Merged: true})
	if err := svc.PollAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	card, err := NewBoardService(db, nil).GetCard(context.Background(), "task-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(card.PullRequests) != 1 || card.PullRequests[0].PRNumber != 500 || card.PullRequests[0].Status.State != PRMerged {
		t.Fatalf("card %+v", card.PullRequests)
	}
}

// A lighter read that moves a status, and a run's read of the pull request
// it waits for, tell every open page.
func TestEveryChangeOfAStatusIsPublished(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	heard := func(t *testing.T, updated <-chan events.Event) {
		t.Helper()
		select {
		case <-updated:
		case <-time.After(time.Second):
			t.Fatal("no EventPRStatusUpdated")
		}
	}
	t.Run("state alone", func(t *testing.T) {
		t.Parallel()
		db, bus := newTestPRStore(t), events.New()
		trackPR(t, db, "task-1", 7, PRWatch{Checks: goPassing})
		updated := bus.Subscribe(events.EventPRStatusUpdated)
		observePRState(ctx, db, bus, "acme/widget", time.Now().Add(time.Second), &store.PRMeta{PRNumber: 7, State: "OPEN", IsDraft: true})
		heard(t, updated)
	})
	t.Run("a run's wait", func(t *testing.T) {
		t.Parallel()
		f, bus := newMergeWait(t, ""), events.New()
		updated := bus.Subscribe(events.EventPRStatusUpdated)
		defer f.workflows.StartPRWaitLoop(ctx, bus, time.Hour)()
		failing := openPR()
		failing.Read.Checks = goFailing
		f.states.set(failing)
		if err := f.workflows.CheckPRWaits(ctx); err != nil {
			t.Fatal(err)
		}
		heard(t, updated)
	})
}

// Each EventPRStatusUpdated names the pull requests it is about.
func TestAPRStatusEventNamesItsPullRequests(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	named := func(t *testing.T, updated <-chan events.Event, want events.PRStatusUpdatedPayload) {
		t.Helper()
		select {
		case ev := <-updated:
			if got, _ := ev.Payload.(events.PRStatusUpdatedPayload); len(want.TaskIDs) > 0 && len(got.TaskIDs) == 0 {
				ev = <-updated // the read of the pull request linked comes first
			}
			if got, _ := ev.Payload.(events.PRStatusUpdatedPayload); !reflect.DeepEqual(got, want) {
				t.Fatalf("the event's payload is %+v, want %+v", ev.Payload, want)
			}
		case <-time.After(time.Second):
			t.Fatal("no EventPRStatusUpdated")
		}
	}
	widget := func(numbers ...int) events.PRStatusUpdatedPayload {
		var p events.PRStatusUpdatedPayload
		for _, n := range numbers {
			p.PRs = append(p.PRs, events.PRRef{Repo: "acme/widget", Number: n})
		}
		return p
	}
	t.Run("a read", func(t *testing.T) {
		t.Parallel()
		db, bus := newTestPRStore(t), events.New()
		updated := bus.Subscribe(events.EventPRStatusUpdated)
		recordPRStatuses(ctx, db, bus, "Acme/Widget", time.Now(), []PRWatch{{Number: 7, State: "open"}, {Number: 8, State: "open"}})
		named(t, updated, widget(7, 8))
	})
	t.Run("a push", func(t *testing.T) {
		t.Parallel()
		db, bus := newTestPRStore(t), events.New()
		trackPR(t, db, "task-1", 7, PRWatch{HeadBranch: "legato/7"})
		trackPR(t, db, "task-2", 8, PRWatch{HeadBranch: "legato/8"})
		updated := bus.Subscribe(events.EventPRStatusUpdated)
		InvalidatePRStatuses(ctx, db, bus, GitPush{Repo: "acme/widget", Refs: []string{"refs/heads/legato/7"}})
		named(t, updated, widget(7))
	})
	t.Run("state alone", func(t *testing.T) {
		t.Parallel()
		db, bus := newTestPRStore(t), events.New()
		trackPR(t, db, "task-1", 7, PRWatch{})
		updated := bus.Subscribe(events.EventPRStatusUpdated)
		observePRState(ctx, db, bus, "acme/widget", time.Now().Add(time.Second), &store.PRMeta{PRNumber: 7, State: "OPEN", IsDraft: true})
		named(t, updated, widget(7))
	})
	t.Run("a card's link", func(t *testing.T) {
		t.Parallel()
		db, bus := newTestPRStore(t), events.New()
		createPRTask(t, db, "task-1")
		updated := bus.Subscribe(events.EventPRStatusUpdated)
		gh := &mockGitHub{prByNumber: map[int]*github.PRStatus{7: {HasPR: true, Number: 7, State: "OPEN", HeadBranch: "feat"}}}
		svc := newTestPRTrackingService(t, db, bus, gh, time.Minute, 10*time.Minute)
		if err := svc.LinkPR(ctx, "task-1", "acme", "widget", 7); err != nil {
			t.Fatal(err)
		}
		want := widget(7)
		want.TaskIDs = []string{"task-1"}
		named(t, updated, want)
	})
}
