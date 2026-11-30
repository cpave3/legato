package service

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/github"
)

// A read keeps whose approval stands at the head, and what merged it.
func TestAReadKeepsWhoApprovedTheHeadAndTheMerge(t *testing.T) {
	t.Parallel()
	pull := pullFixture(t, map[string]string{"state": `"MERGED"`, "mergeCommit": `{"oid":"m1"}`, "latestOpinionatedReviews": `{"nodes":[
		{"state":"APPROVED","author":{"__typename":"User","login":"zoe"},"commit":{"oid":"head1"}},
		{"state":"APPROVED","author":{"__typename":"User","login":"adam"},"commit":{"oid":"head1"}},
		{"state":"APPROVED","author":{"__typename":"User","login":"early"},"commit":{"oid":"older"}},
		{"state":"CHANGES_REQUESTED","author":{"__typename":"User","login":"no"},"commit":{"oid":"head1"}},
		{"state":"APPROVED","author":null,"commit":{"oid":"head1"}}]}`})
	status := newPRStatus("acme/widget", watchOf(pull), workNow)
	if !slices.Equal(status.ApprovedBy, []string{"adam", "zoe"}) || status.MergeCommit != "m1" {
		t.Errorf("approved by %v, merged by %q", status.ApprovedBy, status.MergeCommit)
	}
}

// loginGitHub is a GitHub that says whose token it is, or fails to.
type loginGitHub struct {
	mockGitHub
	login string
	err   error
	asked int
}

func (g *loginGitHub) Login() (string, error) {
	g.asked++
	return g.login, g.err
}

// The operator's login is learned once, with the reads that are due; a token
// that names nobody is not asked at each.
func TestTheOperatorsLoginIsLearnedOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newLinkFixture(t)
	gh := &loginGitHub{err: errors.New("forbidden")}
	svc := NewPRTrackingService(f.db, events.New(), gh, time.Minute, time.Minute).(*prTrackingService)
	now := f.now
	want := func(login string, asked int) {
		t.Helper()
		svc.refreshDueStatuses(ctx, now)
		got, err := f.db.GetInstanceValue(ctx, operatorLoginKey)
		f.ok(err)
		if got != login || gh.asked != asked {
			t.Errorf("at %s: %q after %d asks, want %q after %d", now, got, gh.asked, login, asked)
		}
	}
	want("", 1)
	now = now.Add(time.Minute)
	want("", 1)
	gh.login, gh.err = "cameron", nil
	now = now.Add(operatorLoginRetry)
	want("cameron", 2)
	now = now.Add(operatorLoginRetry)
	want("cameron", 2)
}

// A merge that waits for a required review someone else owes is blocked: the
// operator approved this head, or opened the pull request. While the operator
// can still give it, or is not known, it is the operator's.
func TestAReviewSomeoneElseOwesBlocks(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		operator, author string
		approved         []string
		state, reason    string
	}{
		"the operator approved":             {"Cameron", "app[bot]", []string{"cameron"}, WorkBlocked, "you approved #7"},
		"the operator opened it":            {"cameron", "Cameron", nil, WorkBlocked, "you opened #7"},
		"someone else approved":             {"cameron", "app[bot]", []string{"zoe"}, WorkNeedsReview, ""},
		"nobody has":                        {"cameron", "app[bot]", nil, WorkNeedsReview, ""},
		"who the operator is, nobody knows": {"", "cameron", []string{"cameron"}, WorkNeedsReview, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newEngineFixture(t)
			if tc.operator != "" {
				f.ok(f.db.SetInstanceValue(context.Background(), operatorLoginKey, tc.operator))
			}
			f.task("card")
			needs := func(s *PRStatus) {
				s.Author, s.ApprovedBy, s.ReviewDecision, s.MergeState, s.RequiredApprovals = tc.author, tc.approved, "REVIEW_REQUIRED", "BLOCKED", 2
			}
			f.opened("card", 7, "feat-7", "main", needs)
			f.sweepAll()
			item := f.wantState("card", tc.state)
			if tc.reason == "" {
				f.wantWaits("card")
				return
			}
			f.wantWaits("card", "reviewed_by acme/widget reviewers unmet review")
			if c := item.Conditions[0]; c.Reason != tc.reason || c.Label != "a required review of #7" || c.On != "acme/widget#7" {
				t.Errorf("waits for %+v", c)
			}
			// Unread for too long, it neither clears nor changes.
			f.now = f.now.Add(WorkSourceBudgets[WorkSourceGitHub] + time.Second)
			f.sweepAll()
			f.wantState("card", WorkBlocked)
			f.opened("card", 7, "feat-7", "main", needs, func(s *PRStatus) { s.ReviewDecision, s.MergeState = "APPROVED", "CLEAN" })
			f.sweepAll()
			f.wantState("card", WorkReadyToMerge)
			f.wantWaits("card")
		})
	}
}

// Running is met once the instance's commit contains every merge of the card;
// where that cannot be told it stands, and blocks nothing.
func TestRunningWaitsForTheInstancesCommit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	contained := map[string]bool{"m1": true}
	f.engine.opts.Commit = "abc123-dirty"
	f.engine.opts.Contains = func(_ context.Context, repo, commit, other string) (bool, bool) {
		if repo != "acme/widget" || (commit != "abc123" && commit != "def456") {
			t.Errorf("asked of %s at %s", repo, commit)
		}
		has, known := contained[other+"@"+commit]
		if !known {
			has, known = contained[other]
		}
		return has, known
	}
	here, err := InstanceID(ctx, f.db)
	f.ok(err)
	f.task("card", "elsewhere", "dep")
	f.opened("card", 1, "feat-1", "main")
	f.opened("elsewhere", 2, "feat-2", "main")
	f.opened("dep", 3, "feat-3", "main")
	f.opened("dep", 4, "feat-4", "main")
	f.exec(`INSERT INTO workers (instance_id, address, name, main_name, token_secret, paired_at, last_pull_at, advert) VALUES ('w-1', 'https://box', 'box', 'desk', 's', ?, ?, '{"version":"dev","commit":"def456"}')`,
		f.now.Format(time.RFC3339), f.now.Format(time.RFC3339))
	f.declared("card", WorkPredicateRunning, "dep@"+here)
	f.declared("elsewhere", WorkPredicateRunning, "dep@w-1")
	f.sweepAll()
	f.wantState("card", WorkBlocked)
	f.wantState("elsewhere", WorkBlocked)
	if a, b := f.item("card").Conditions[0], f.item("elsewhere").Conditions[0]; a.Label != "dep to run here" || b.Label != "dep to run on box" || a.Of == nil || a.Of.TaskID != "dep" {
		t.Errorf("waits for %+v and %+v", a, b)
	}

	merged := func(number int, commit string) {
		f.status(number, "merged", "sha", f.now, func(s *PRStatus) { s.MergeCommit = commit })
	}
	merged(3, "m1")
	f.linked("dep")
	f.wantState("card", WorkBlocked) // the other is open

	merged(4, "m2")
	f.linked("dep")
	f.wantState("card", WorkBlocked) // not known yet: as it was
	if c := f.item("card").Conditions[0]; !c.LastKnown {
		t.Errorf("waits for %+v", c)
	}

	contained["m2@abc123"], contained["m2@def456"] = true, false
	f.linked("dep")
	f.wantState("card", WorkReadyToMerge)
	f.wantState("elsewhere", WorkBlocked)
	contained["m2@def456"] = true
	f.sweepAll()
	f.wantState("elsewhere", WorkReadyToMerge)
}

// What a condition waits for is read though no card tracks it: a pull request
// never read, an open one that is due, and the merge commit of one that was
// seen merged without it.
func TestWhatAConditionWaitsForIsRead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.task("card", "dep")
	f.opened("card", 1, "feat-1", "main")
	f.opened("dep", 4, "feat-4", "main")
	f.sweepAll()
	f.declared("card", WorkPredicateMerged, "acme/widget#2")
	f.declared("card", WorkPredicateMerged, "acme/widget#3")
	f.declared("card", WorkPredicateRunning, "dep@x")
	f.now = f.now.Add(time.Hour)
	f.status(3, "open", "sha-3", f.now.Add(-time.Hour))
	f.status(4, "merged", "sha-4", f.now.Add(-10*time.Minute))
	gh := &mockGitHub{pulls: map[int]github.Pull{
		2: {Number: 2, State: "OPEN"}, 3: {Number: 3, State: "MERGED"}, 4: {Number: 4, State: "MERGED", MergeCommit: &github.PullCommit{Oid: "m4"}},
	}}
	svc := NewPRTrackingService(f.db, nil, gh, 10*time.Minute, 10*time.Minute).(*prTrackingService)
	svc.refreshDueStatuses(ctx, f.now)
	got := prStatuses(ctx, f.db, "acme/widget", []int{2, 3, 4})
	if got[2].State != "open" || got[3].State != "merged" || got[4].MergeCommit != "m4" {
		t.Errorf("read %+v", got)
	}
}
