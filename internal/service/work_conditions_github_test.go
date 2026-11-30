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
	login, mark string
	err         error
	asked       int
}

func (g *loginGitHub) TokenMark() string { return g.mark }

func (g *loginGitHub) Login() (string, error) {
	g.asked++
	return g.login, g.err
}

// The operator's login is learned with the reads that are due, and again each
// day, which a GitHub that does not answer leaves as it was; a token that
// names nobody is not asked at each. Another token's login is forgotten at
// once, whether or not it says whose it is.
func TestTheOperatorsLoginIsLearned(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newLinkFixture(t)
	gh := &loginGitHub{mark: "a", err: errors.New("forbidden")}
	start := func() *prTrackingService {
		return NewPRTrackingService(f.db, events.New(), gh, time.Minute, time.Minute).(*prTrackingService)
	}
	svc, now := start(), f.now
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
	now = now.Add(time.Hour)
	want("cameron", 2)
	now = now.Add(23 * time.Hour)
	want("cameron", 2)
	gh.err = errors.New("down")
	now = now.Add(time.Hour)
	want("cameron", 3)
	gh.login, gh.err = "cameron-renamed", nil
	now = now.Add(time.Hour)
	want("cameron-renamed", 4)

	svc, gh.err = start(), errors.New("down")
	want("cameron-renamed", 5) // another process, the same token
	svc, gh.mark = start(), "b"
	want("", 6)
	gh.login, gh.err = "zoe", nil
	now = now.Add(time.Hour)
	want("zoe", 7)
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
			f.wantWaits("card", "reviewed_by acme/widget#7 unmet review")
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

// A pull request that is pushed to, or whose merge GitHub works out again,
// still waits for the review it did until it is read.
func TestAReviewIsOwedUntilThePullRequestIsReadAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.ok(f.db.SetInstanceValue(ctx, operatorLoginKey, "cameron"))
	f.task("card", "fresh")
	needs := func(s *PRStatus) {
		s.ApprovedBy, s.ReviewDecision, s.MergeState = []string{"cameron"}, "REVIEW_REQUIRED", "BLOCKED"
	}
	f.opened("card", 7, "feat-7", "main", needs)
	f.sweepAll()
	f.wantState("card", WorkBlocked)
	_, err := f.db.MarkPRStatusStale(ctx, "acme/widget", "feat-7", f.now)
	f.ok(err)
	// Nothing was owed of one that was never read before its push.
	f.opened("fresh", 8, "feat-8", "main", needs)
	_, err = f.db.MarkPRStatusStale(ctx, "acme/widget", "feat-8", f.now)
	f.ok(err)
	for range 2 {
		f.sweepAll()
		if c := f.wantState("card", WorkBlocked).Conditions; len(c) != 1 || !c[0].LastKnown {
			t.Errorf("waits for %+v, want it as last known", c)
		}
		f.wantWaits("fresh")
	}
	f.now = f.now.Add(time.Minute)
	f.opened("card", 7, "feat-7", "main", needs, func(s *PRStatus) {
		s.Head, s.ReviewDecision, s.Mergeable, s.MergeState = "sha-9", "", "UNKNOWN", "UNKNOWN"
	})
	f.exec(`UPDATE pr_status SET stale_at = ''`)
	f.sweepAll()
	f.wantState("card", WorkBlocked)
	f.now = f.now.Add(time.Minute)
	f.opened("card", 7, "feat-7", "main", needs, func(s *PRStatus) { s.Head, s.ReviewDecision, s.MergeState = "sha-9", "APPROVED", "CLEAN" })
	f.sweepAll()
	f.wantState("card", WorkReadyToMerge)
	f.wantWaits("card")
}

// Each review that is owed is of its own pull request: two of a repository are
// two groups of the Blocked lane.
func TestEachOwedReviewIsItsOwnGroup(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.ok(f.db.SetInstanceValue(ctx, operatorLoginKey, "cameron"))
	f.task("a", "b")
	for i, card := range []string{"a", "b"} {
		f.opened(card, 7+i, "feat-"+card, "main", func(s *PRStatus) {
			s.ApprovedBy, s.ReviewDecision, s.MergeState = []string{"cameron"}, "REVIEW_REQUIRED", "BLOCKED"
		})
	}
	f.sweepAll()
	groups := newWorkWaiting(f.list().Items).groups()
	if len(groups) != 2 || groups[0].Label != "a required review of #7" || groups[0].Unblocks.Count != 1 || groups[1].Label != "a required review of #8" {
		t.Errorf("groups %+v", groups)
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

	// A worker that has not been heard of neither clears nor adds a block.
	late := f.now
	f.now = f.now.Add(WorkSourceBudgets[WorkSourceWorker] + time.Second)
	contained["m2@def456"] = true
	f.task("newer")
	f.opened("newer", 5, "feat-5", "main")
	f.declared("newer", WorkPredicateRunning, "dep@w-1")
	f.sweepAll()
	if c := f.wantState("elsewhere", WorkBlocked).Conditions[0]; !c.LastKnown {
		t.Errorf("on a silent worker: waits for %+v", c)
	}
	f.wantState("newer", WorkReadyToMerge)
	f.wantWaits("newer", "running dep@w-1 unknown agent")
	f.now = late

	contained["m2@abc123"], contained["m2@def456"] = true, false
	f.linked("dep")
	f.wantState("card", WorkReadyToMerge)
	f.wantState("elsewhere", WorkBlocked)
	contained["m2@def456"] = true
	f.sweepAll()
	f.wantState("elsewhere", WorkReadyToMerge)
}

// A recompute, which keeps others waiting, asks only what is remembered.
func TestARecomputeRunsNoGit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.task("card", "dep")
	f.status(3, "merged", "sha", f.now, func(s *PRStatus) { s.MergeCommit = "m1" })
	f.track("dep", "feat-3", 3)
	here, err := InstanceID(ctx, f.db)
	f.ok(err)
	remembered, ran := false, 0
	f.engine.opts.Commit = "abc123"
	f.engine.opts.Contains = func(context.Context, string, string, string) (bool, bool) { ran++; return true, true }
	f.engine.opts.Contained = func(string, string, string) (bool, bool) { return remembered, remembered }
	f.idle("card")
	f.declared("card", WorkPredicateRunning, "dep@"+here)
	f.sweepAll()
	f.wantWaits("card", "running dep@"+here+" unknown agent")
	if ran != 0 {
		t.Errorf("ran git %d times", ran)
	}
	if facts, err := f.engine.Facts(ctx, "card"); err != nil || ran == 0 || facts.Conditions[0].answer() != WorkMet {
		t.Errorf("what is read for a person: %+v, %v", facts, err)
	}
	remembered = true
	f.sweepAll()
	f.wantWaits("card")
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

// missingGitHub has no pull request of some numbers, and says which it was
// asked for, each read together.
type missingGitHub struct {
	mockGitHub
	missing []int
	reads   [][]int
}

func (g *missingGitHub) ReadPulls(owner, repo string, numbers []int) ([]github.Pull, error) {
	g.reads = append(g.reads, numbers)
	for _, n := range numbers {
		if slices.Contains(g.missing, n) {
			return nil, &github.APIError{Kind: github.ErrorNotFound}
		}
	}
	return g.mockGitHub.ReadPulls(owner, repo, numbers)
}

// A pull request that was declared and is not there costs its repository's
// others nothing: what only a condition waits for is read apart from them,
// one at a time, and one that fails ever more rarely.
func TestADeclaredPullRequestThatIsNotThereBreaksNoOthers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.task("card")
	for number := 1; number <= 3; number++ {
		f.track("card", "feat-"+string(rune('0'+number)), number)
	}
	for _, target := range []string{"acme/widget#8", "acme/widget#9", "acme/widget#10"} {
		f.declared("card", WorkPredicateMerged, target)
	}
	gh := &missingGitHub{missing: []int{8, 9}}
	svc := NewPRTrackingService(f.db, nil, gh, time.Hour, time.Hour).(*prTrackingService)
	now := time.Now() // what is read is kept at the time it is
	read := func(after time.Duration) [][]int {
		now, gh.reads = now.Add(after), nil
		svc.refreshDueStatuses(ctx, now)
		return gh.reads
	}
	same := func(got, want [][]int) bool { return slices.EqualFunc(got, want, slices.Equal[[]int]) }
	if got, want := read(0), [][]int{{1, 2, 3}, {10}, {8}, {9}}; !same(got, want) {
		t.Errorf("read %v, want %v", got, want)
	}
	if got := prStatuses(ctx, f.db, "acme/widget", []int{1, 2, 3, 10}); len(got) != 4 {
		t.Errorf("kept %d", len(got))
	}
	failed := [][]int{{8}, {9}}
	for _, tc := range []struct {
		after time.Duration
		want  [][]int
	}{
		{59 * time.Second, nil}, {time.Second, failed}, {4 * time.Minute, nil}, {time.Minute, failed}, {14 * time.Minute, nil}, {time.Minute, failed}, {59 * time.Minute, nil}, {time.Minute, failed}, {59 * time.Minute, nil}, {time.Minute, failed},
	} {
		missing := slices.DeleteFunc(read(tc.after), func(numbers []int) bool {
			return slices.Equal(numbers, []int{1, 2, 3}) || slices.Equal(numbers, []int{10})
		})
		if !same(missing, tc.want) {
			t.Errorf("after %s read %v, want %v", tc.after, missing, tc.want)
		}
	}
	// One that comes to be there is read like any other from then on.
	gh.missing, gh.pulls = []int{9}, map[int]github.Pull{8: {Number: 8, State: "MERGED"}}
	read(time.Hour)
	if got := prStatuses(ctx, f.db, "acme/widget", []int{8}); got[8].State != PRMerged {
		t.Errorf("kept %+v", got)
	}
}
