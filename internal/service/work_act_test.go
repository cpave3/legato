package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/github"
	"github.com/cpave3/legato/internal/engine/store"
)

// actFixture is an engine whose reads of GitHub a test answers.
type actFixture struct {
	*engineFixture
	mu   sync.Mutex
	read []int
	// github is what the next read finds of each pull request, kept as it is
	// read; one it does not name is found as it was.
	github map[int]func()
	fails  error
}

func newActFixture(t *testing.T) *actFixture {
	f := &actFixture{engineFixture: newEngineFixture(t), github: map[int]func(){}}
	f.engine.opts.ReadPRAgain = time.Millisecond
	f.engine.opts.ReadPR = func(_ context.Context, _ string, number int) error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.read = append(f.read, number)
		if f.fails != nil {
			return f.fails
		}
		if found := f.github[number]; found != nil {
			found()
		}
		return nil
	}
	return f
}

func (f *actFixture) reads() []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	got := f.read
	f.read = nil
	slices.Sort(got)
	return got
}

func (f *actFixture) press(card string, act WorkAct) (*WorkActed, error) {
	return f.engine.Act(context.Background(), OperatorCaller(), card, act)
}

func (f *actFixture) waiting(card string) *WorkWaiting {
	f.t.Helper()
	if d := f.item(card).Decision; d != nil {
		return d.Waiting
	}
	return nil
}

func (f *actFixture) kept() int {
	f.t.Helper()
	rows, err := f.db.ListWorkActs(context.Background())
	f.ok(err)
	return len(rows)
}

const mergeSeven = "merge:acme/widget#7"

// A press of Merge reads the pull request, and then waits for GitHub, as every
// process serves it; the row leaves once it merged, and the wait with it.
func TestAMergeThatWasPressedWaitsUntilItMerged(t *testing.T) {
	t.Parallel()
	f := newActFixture(t)
	f.task("card")
	f.opened("card", 7, "feat-7", "main")
	f.sweepAll()
	f.told = nil
	acted, err := f.press("card", WorkAct{Decision: mergeSeven, Revision: f.item("card").Revision, Verb: "Merge #7"})
	f.ok(err)
	if w := acted.Decision.Waiting; w == nil || w.Text != "Opened on GitHub. This row leaves when GitHub says #7 is merged." || !w.Until.Equal(f.now.Add(10*time.Minute).Truncate(time.Second)) {
		t.Fatalf("waiting %+v", w)
	}
	if got := f.reads(); !slices.Equal(got, []int{7}) {
		t.Errorf("read %v", got)
	}
	if f.item("card").State != WorkReadyToMerge {
		t.Error("the press moved the row")
	}
	if len(f.told) != 1 || !slices.Equal(f.told[0].TaskIDs, []string{"card"}) || f.told[0].Sweep {
		t.Errorf("told %+v", f.told)
	}
	// Another process, or the same after a restart, serves it.
	other := NewWorkEngine(f.db, WorkEngineOptions{Now: func() time.Time { return f.now }})
	item, err := other.Get(context.Background(), "card")
	f.ok(err)
	view, err := other.List(context.Background())
	f.ok(err)
	if item.Decision.Waiting == nil || view.Items[0].Decision.Waiting == nil {
		t.Errorf("elsewhere: %+v, %+v", item.Decision.Waiting, view.Items[0].Decision.Waiting)
	}
	// Worked out again without a change, it waits on.
	f.sweepAll()
	if f.waiting("card") == nil {
		t.Error("a sweep dropped the wait")
	}
	f.status(7, "merged", "sha-7", f.now.Add(time.Second))
	f.linked("card")
	if f.item("card").Decision != nil || f.kept() != 0 {
		t.Errorf("merged: %+v, %d kept", f.item("card").Decision, f.kept())
	}
}

// Ten minutes without the truth changing, the row is as it was; everyone is
// told, and nothing of the press is left.
func TestAPressWaitsTenMinutes(t *testing.T) {
	t.Parallel()
	f := newActFixture(t)
	f.task("card")
	f.opened("card", 7, "feat-7", "main")
	f.sweepAll()
	_, err := f.press("card", WorkAct{Decision: mergeSeven})
	f.ok(err)
	f.now = f.now.Add(10*time.Minute - time.Second)
	if f.waiting("card") == nil {
		t.Error("it waits no more")
	}
	f.now = f.now.Add(time.Second)
	if f.waiting("card") != nil || f.item("card").Decision == nil {
		t.Errorf("after 10 minutes: %+v", f.item("card").Decision)
	}
	f.status(7, "open", "sha-7", f.now)
	f.told = nil
	f.sweepAll()
	if f.kept() != 0 || !slices.Contains(f.told[0].TaskIDs, "card") {
		t.Errorf("%d kept, told %+v", f.kept(), f.told)
	}
}

// A decision that no longer holds is refused with the item as it is.
func TestAPressOfWhatNoLongerHolds(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		found func(*actFixture)
		why   string
		state string
	}{
		"pushed to": {func(f *actFixture) {
			f.status(7, "open", "sha-8", f.now.Add(time.Second), func(s *PRStatus) { s.Checks = []PRCheck{{Name: "go", State: CheckPending}} })
		}, "#7 changed: checks running (go)", WorkBuilding},
		"merged": {func(f *actFixture) { f.status(7, "merged", "sha-7", f.now.Add(time.Second)) }, "#7 was merged", WorkDone},
		"closed": {func(f *actFixture) { f.status(7, "closed", "sha-7", f.now.Add(time.Second)) }, "#7 was closed without merging", WorkDone},
		"auto-merge": {func(f *actFixture) {
			f.status(7, "open", "sha-7", f.now.Add(time.Second), func(s *PRStatus) { s.AutoMerge = true })
		}, "No longer: ", WorkLanding},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newActFixture(t)
			f.task("card")
			f.opened("card", 7, "feat-7", "main")
			f.sweepAll()
			f.github[7] = func() { tc.found(f) }
			for _, check := range []bool{false, true} {
				_, err := f.press("card", WorkAct{Decision: mergeSeven, Check: check})
				var moved *WorkActMoved
				if !errors.As(err, &moved) || !strings.HasPrefix(moved.Why, tc.why) || moved.Item.State != tc.state || moved.Item.TaskID != "card" {
					t.Fatalf("check %v: %v, %+v", check, err, moved)
				}
			}
			if f.kept() != 0 {
				t.Error("it was kept as waiting")
			}
		})
	}
}

// A moved head that the loop does not approve is no merge.
func TestAMovedHeadIsRefusedWithTheNewState(t *testing.T) {
	t.Parallel()
	f := newActFixture(t)
	f.task("card")
	f.opened("card", 7, "feat-7", "main")
	f.sweepAll()
	f.github[7] = func() {
		f.ok(func() error {
			_, err := f.db.MarkPRStatusStale(context.Background(), "acme/widget", "feat-7", f.now.Add(time.Minute))
			return err
		}())
	}
	_, err := f.press("card", WorkAct{Decision: mergeSeven, Verb: "Merge #7", Revision: 1})
	var moved *WorkActMoved
	if !errors.As(err, &moved) || moved.Why != "#7 changed: new commits: not read yet" || moved.Item.Decision != nil {
		t.Errorf("%v, %+v", err, moved)
	}
}

// What cannot be read is not taken at its word: the press is refused, and says
// so.
func TestAPressWhoseSourceCannotBeRead(t *testing.T) {
	t.Parallel()
	f := newActFixture(t)
	f.task("card")
	f.opened("card", 7, "feat-7", "main")
	f.sweepAll()
	refused := func(name, says string) {
		t.Helper()
		_, err := f.press("card", WorkAct{Decision: mergeSeven})
		if !errors.Is(err, ErrActSource) || !strings.Contains(err.Error(), says) || f.kept() != 0 {
			t.Errorf("%s: %v, %d kept", name, err, f.kept())
		}
	}
	reads := f.engine.opts.ReadPR
	f.engine.opts.ReadPR = nil
	refused("no GitHub", "does not read it")
	f.engine.opts.ReadPR = reads
	f.fails = &github.APIError{Kind: github.ErrorServer, Message: "unavailable"}
	refused("GitHub down", "unavailable")
	f.fails = nil
	blocked := make(chan struct{})
	f.engine.opts.ReadPRWait = 10 * time.Millisecond
	f.github[7] = func() { <-blocked }
	refused("GitHub slow", "did not answer in time")
	close(blocked)
	f.engine.opts.ReadPRWait = 0
	// Read, and nothing kept of it: as last known.
	f.now = f.now.Add(time.Minute)
	f.status(7, "open", "sha-7", f.now.Add(-time.Hour))
	f.exec(`UPDATE pr_status SET read_at = ?`, store.PRStatusTime(f.now.Add(-time.Hour)))
	refused("not kept", "as last known")
	f.now = f.now.Add(time.Hour)
	refused("no sweep", "works out no states")
}

// GitHub may first say that it works out whether a pull request merges: it is
// asked again before anything is said of it.
func TestAPressWaitsWhileGitHubWorksTheMergeOut(t *testing.T) {
	t.Parallel()
	f := newActFixture(t)
	f.task("card")
	f.opened("card", 7, "feat-7", "main")
	f.sweepAll()
	asked := 0
	f.github[7] = func() {
		asked++
		f.status(7, "open", "sha-7", f.now.Add(time.Duration(asked)*time.Second), func(s *PRStatus) {
			s.HeadBranch, s.BaseBranch = "feat-7", "main"
			if asked == 1 {
				s.Mergeable, s.MergeState = githubMergeUnknown, githubMergeUnknown
			}
		})
	}
	if _, err := f.press("card", WorkAct{Decision: mergeSeven}); err != nil || asked != 2 {
		t.Errorf("%v, asked %d times", err, asked)
	}
}

// Another revision of the same decision is accepted, pressing again is
// harmless, and a merge that is now despite other checks is another act.
func TestPressingAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newActFixture(t)
	f.task("card")
	f.opened("card", 7, "feat-7", "main")
	f.sweepAll()
	first, err := f.press("card", WorkAct{Decision: mergeSeven, Revision: 99})
	f.ok(err)
	f.now = f.now.Add(time.Minute)
	var pressed sync.WaitGroup
	for range 4 {
		pressed.Go(func() {
			_, err := f.press("card", WorkAct{Decision: mergeSeven, Revision: 1})
			f.ok(err)
		})
	}
	pressed.Wait()
	again := f.waiting("card")
	if f.kept() != 1 || !again.Since.Equal(first.Decision.Waiting.Since.Add(time.Minute)) {
		t.Errorf("%d kept, %+v", f.kept(), again)
	}
	// An earlier press that is taken back takes no later one.
	f.ok(f.engine.Unact(ctx, OperatorCaller(), "card", first.Decision.Waiting.ID))
	if f.waiting("card") == nil {
		t.Error("the later press went")
	}
	f.ok(f.engine.Unact(ctx, OperatorCaller(), "card", again.ID))
	if f.waiting("card") != nil {
		t.Error("it was not taken back")
	}
	f.github[7] = func() {
		f.status(7, "open", "sha-7", f.now, func(s *PRStatus) {
			s.HeadBranch, s.BaseBranch, s.Checks = "feat-7", "main", []PRCheck{{Name: "e2e", State: CheckFailingOnBase}}
		})
	}
	_, err = f.press("card", WorkAct{Decision: mergeSeven, Verb: "Merge #7"})
	var moved *WorkActMoved
	if !errors.As(err, &moved) || moved.Item.Decision.Verb != "Merge #7 despite e2e failing" {
		t.Errorf("with another check failing: %v", err)
	}
	if _, err := f.press("card", WorkAct{Decision: mergeSeven, Verb: "Merge #7 despite e2e failing"}); err != nil {
		t.Errorf("pressed as it is: %v", err)
	}
}

// A last-known row is read now: its pull request and the others of the item
// that are behind, and the row is certain, or moves.
func TestALastKnownRowIsChecked(t *testing.T) {
	t.Parallel()
	f := newActFixture(t)
	f.task("card")
	f.opened("card", 7, "feat-7", "main")
	f.opened("card", 8, "feat-8", "main")
	f.sweepAll()
	f.now = f.now.Add(time.Hour)
	f.sweepAll()
	if !f.item("card").Decision.LastKnown {
		t.Fatal("not last known")
	}
	for number, branch := range map[int]string{7: "feat-7", 8: "feat-8"} {
		f.github[number] = func() {
			f.status(number, "open", "sha", f.now, func(s *PRStatus) { s.HeadBranch, s.BaseBranch = branch, "main" })
		}
	}
	acted, err := f.press("card", WorkAct{Decision: mergeSeven, Check: true})
	f.ok(err)
	if acted.Decision.LastKnown || acted.Decision.Waiting != nil || !slices.Equal(f.reads(), []int{7, 8}) {
		t.Errorf("checked: %+v", acted.Decision)
	}
	f.linked("card")
	if item := f.item("card"); item.Decision.LastKnown {
		t.Errorf("the row: %+v", item.Decision)
	}
}

// A choice is kept as waiting with its words; one there is not is refused, and
// opening what is decided in Legato keeps nothing.
func TestAChoiceThatWasSent(t *testing.T) {
	t.Parallel()
	f := newActFixture(t)
	f.task("card")
	f.run("wr-1", "card", "")
	f.exec(`UPDATE workflow_runs SET status = 'waiting'`)
	loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "card"}, store.ReviewLoopPR{Number: 7, AuthorTask: "card"})
	f.exec(`UPDATE review_loops SET phase = 'stuck', reason = 'new blockers' WHERE id = ?`, loop)
	f.sweepAll()
	id := f.wantState("card", WorkNeedsDecision).Decision.ID
	if _, err := f.press("card", WorkAct{Decision: id, Choice: "merge"}); !errors.Is(err, ErrActInvalid) {
		t.Errorf("a choice there is not: %v", err)
	}
	_, err := f.press("card", WorkAct{Decision: id})
	f.ok(err)
	if f.kept() != 0 {
		t.Error("opening it was kept")
	}
	acted, err := f.press("card", WorkAct{Decision: id, Choice: "another_pass"})
	f.ok(err)
	if w := f.waiting("card"); w == nil || w.Choice != "another_pass" || w.Text != "Run another pass: sent. This row leaves when the review goes on." || acted.Decision.On.LoopID != loop {
		t.Errorf("waiting %+v, on %+v", w, acted.Decision.On)
	}
	if len(f.reads()) != 0 {
		t.Error("GitHub was read")
	}
	f.exec(`UPDATE review_loops SET phase = 'reviewing' WHERE id = ?`, loop)
	f.linked("card")
	if f.kept() != 0 {
		t.Error("the wait outlived its decision")
	}
}

// Only the operator acts: not the Reeve, on a merge, a review, a plan or a
// brief, nor an agent or the steward.
func TestOnlyTheOperatorActs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newActFixture(t)
	f.task("card")
	f.opened("card", 7, "feat-7", "main")
	f.sweepAll()
	for _, by := range []WorkCaller{{Kind: WorkFromReeve, Name: "reeve-1"}, {Kind: WorkFromAgent, TaskID: "card"}, {Kind: WorkFromSteward}, {}} {
		for _, id := range []string{mergeSeven, "review:acme/widget#7", "plan:p@1", "brief:b"} {
			if _, err := f.engine.Act(ctx, by, "card", WorkAct{Decision: id}); !errors.Is(err, ErrActNotAllowed) {
				t.Errorf("%s, %s: %v", by.Kind, id, err)
			}
		}
		if err := f.engine.Unact(ctx, by, "card", 1); !errors.Is(err, ErrActNotAllowed) {
			t.Errorf("%s: %v", by.Kind, err)
		}
	}
	if len(f.reads()) != 0 || f.kept() != 0 {
		t.Error("something was read or kept")
	}
	if _, err := f.press("card", WorkAct{}); !errors.Is(err, ErrActInvalid) {
		t.Errorf("no decision: %v", err)
	}
	if _, err := f.press("none", WorkAct{Decision: "x:y"}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("no card: %v", err)
	}
}

// A pull request that was opened is read every 15 seconds for 5 minutes, and
// then no more than any other; one that cannot be read, once a minute.
func TestAPullRequestThatWasOpenedIsReadOften(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newActFixture(t)
	f.task("card")
	f.opened("card", 7, "feat-7", "main")
	f.sweepAll()
	_, err := f.press("card", WorkAct{Decision: mergeSeven})
	f.ok(err)
	f.reads()
	ticks := func(long time.Duration) int {
		for end := f.now.Add(long); f.now.Before(end); {
			f.now = f.now.Add(WorkActReadTick)
			f.engine.ReadWaiting(ctx)
		}
		return len(f.reads())
	}
	if got := ticks(time.Minute); got != 4 {
		t.Errorf("read %d times in a minute, want 4", got)
	}
	f.fails = &github.APIError{Kind: github.ErrorRateLimit}
	if got := ticks(2 * time.Minute); got != 2 {
		t.Errorf("read %d times in 2 minutes while it fails, want 2", got)
	}
	f.fails = nil
	if got := ticks(2 * time.Minute); got < 7 || got > 8 {
		t.Errorf("read %d times in the last 2 minutes, want 7 or 8", got)
	}
	if got := ticks(5 * time.Minute); got != 0 {
		t.Errorf("read %d times after 5 minutes", got)
	}
}

// A press asks GitHub through the read-only client, and for nothing but a
// read.
func TestAPressWritesNothingToGitHub(t *testing.T) {
	t.Parallel()
	f := newActFixture(t)
	f.task("card")
	f.opened("card", 7, "feat-7", "main")
	f.sweepAll()
	var asked []string
	client, err := github.New(github.Options{Token: "token", HTTPClient: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		asked = append(asked, r.Method+" "+r.URL.Path)
		if strings.Contains(string(body), "mutation") {
			t.Errorf("a write: %s", body)
		}
		return &http.Response{StatusCode: http.StatusInternalServerError, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{}`)), Request: r}, nil
	})}})
	f.ok(err)
	tracking := NewPRTrackingService(f.db, nil, client, 0, 0).(PRStatusReader)
	f.engine.opts.ReadPR = func(ctx context.Context, repo string, number int) error {
		_, err := tracking.ReadPRStatus(ctx, repo, number)
		return err
	}
	if _, err := f.press("card", WorkAct{Decision: mergeSeven}); !errors.Is(err, ErrActSource) {
		t.Errorf("%v", err)
	}
	if len(asked) == 0 || slices.ContainsFunc(asked, func(call string) bool { return call != "POST /graphql" && !strings.HasPrefix(call, "GET ") }) {
		t.Errorf("asked %v", asked)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// settling says GitHub works out whether a pull request merges, as it does of
// every other one once one merged.
func settling(branch string) func(*PRStatus) {
	return func(s *PRStatus) {
		s.HeadBranch, s.BaseBranch = branch, "main"
		s.Mergeable, s.MergeState = githubMergeUnknown, githubMergeUnknown
	}
}

// One merge of an item's has GitHub work out the others again: what was
// pressed of those waits on, and is read until it is known.
func TestAMergeWaitsWhileAnotherSettlesIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newActFixture(t)
	f.task("card")
	for number, branch := range map[int]string{7: "feat-7", 8: "feat-8", 9: "feat-9"} {
		f.opened("card", number, branch, "main")
	}
	f.sweepAll()
	for _, id := range []string{mergeSeven, "merge:acme/widget#8", "merge:acme/widget#9"} {
		_, err := f.press("card", WorkAct{Decision: id})
		f.ok(err)
	}
	f.status(7, "merged", "sha-7", f.now.Add(time.Second))
	f.status(8, "open", "sha-8", f.now.Add(time.Second), settling("feat-8"))
	f.linked("card")
	if item := f.item("card"); item.Decision != nil || f.kept() != 2 {
		t.Fatalf("while it settles: %+v, %d kept, want #8's and #9's", item.Decision, f.kept())
	}
	// Read again while GitHub works it out.
	asked := 0
	f.github[8] = func() {
		f.status(8, "open", "sha-8", f.now.Add(time.Duration(2+asked)*time.Second), func(s *PRStatus) {
			s.HeadBranch, s.BaseBranch = "feat-8", "main"
			if asked++; asked == 1 {
				settling("feat-8")(s)
			}
		})
	}
	f.now = f.now.Add(workActReadEvery)
	f.engine.ReadWaiting(ctx)
	if asked != 2 {
		t.Errorf("asked %d times", asked)
	}
	f.linked("card")
	if item := f.item("card"); item.State != WorkReadyToMerge || item.Decision.Waiting == nil || item.Also[0].Waiting == nil {
		t.Errorf("settled: %s, %+v", item.State, item.Decision)
	}
	// Settled the other way, it ends; ten minutes end one that never settles.
	f.status(9, "open", "sha-9", f.now.Add(10*time.Second), settling("feat-9"))
	f.status(8, "open", "sha-8b", f.now.Add(10*time.Second), func(s *PRStatus) {
		s.HeadBranch, s.BaseBranch, s.Checks = "feat-8", "main", []PRCheck{{Name: "go", State: CheckPending}}
	})
	f.linked("card")
	if f.kept() != 1 {
		t.Errorf("%d kept, want #9's alone", f.kept())
	}
	f.now = f.now.Add(workActWaits)
	f.linked("card")
	if f.kept() != 0 {
		t.Errorf("%d kept after 10 minutes", f.kept())
	}
}

// A card away on a worker is read by its worker.
func TestAnAwayCardsPullRequestsAreNotRead(t *testing.T) {
	t.Parallel()
	f := newActFixture(t)
	f.task("card")
	f.opened("card", 7, "feat-7", "main")
	f.sweepAll()
	_, err := f.press("card", WorkAct{Decision: mergeSeven})
	f.ok(err)
	f.reads()
	f.exec(`INSERT INTO away_tasks (handoff_id, task_id, worker_instance_id, state, purpose, kind, repo, branch, left_column, created_at, updated_at)
		VALUES ('h-1', 'card', 'w-1', 'away', 'make_change', 'new_branch', 'acme/widget', 'b', 'Doing', ?, ?)`, f.now.Format(time.RFC3339), f.now.Format(time.RFC3339))
	f.now = f.now.Add(time.Minute)
	f.engine.ReadWaiting(context.Background())
	if got := f.reads(); len(got) != 0 {
		t.Errorf("read %v", got)
	}
}

// A last-known row of many pull requests is checked too, so many at a time.
func TestALongStackIsChecked(t *testing.T) {
	t.Parallel()
	f := newActFixture(t)
	f.task("card")
	const layers = 2*workActReads + 3
	branch := func(number int) string { return fmt.Sprintf("feat-%d", number) }
	for number := 1; number <= layers; number++ {
		f.opened("card", number, branch(number), "main")
	}
	f.sweepAll()
	f.now = f.now.Add(time.Hour)
	f.sweepAll()
	asking, most := 0, 0
	f.engine.opts.ReadPR = func(_ context.Context, _ string, number int) error {
		f.mu.Lock()
		f.read, asking = append(f.read, number), asking+1
		most = max(most, asking)
		f.mu.Unlock()
		time.Sleep(time.Millisecond)
		defer func() { f.mu.Lock(); asking--; f.mu.Unlock() }()
		f.status(number, "open", "sha", f.now, func(s *PRStatus) { s.HeadBranch, s.BaseBranch = branch(number), "main" })
		return nil
	}
	acted, err := f.press("card", WorkAct{Decision: f.item("card").Decision.ID, Check: true})
	f.ok(err)
	if acted.Decision.LastKnown || len(f.reads()) != layers || most > workActReads {
		t.Errorf("checked: %+v, %d at once", acted.Decision, most)
	}
}
