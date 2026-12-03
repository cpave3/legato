package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// events are the decisions logged of a card, oldest first: what became of
// each.
func (f *engineFixture) decisionsLogged(card string) []string {
	f.t.Helper()
	lines, err := f.db.ListWorkDecisionLog(context.Background(), time.Time{})
	f.ok(err)
	out := []string{}
	for _, line := range lines {
		if line.TaskID == card {
			out = append(out, line.Event+" "+line.Decision)
		}
	}
	return out
}

func (f *engineFixture) wantLogged(card string, want ...string) {
	f.t.Helper()
	if got := f.decisionsLogged(card); !slices.Equal(got, want) {
		f.t.Errorf("logged of %s: %q, want %q", card, got, want)
	}
}

func (f *engineFixture) operatorIs(login string) {
	f.t.Helper()
	f.ok(f.db.SetInstanceValue(context.Background(), operatorLoginKey, login))
}

func mergedAt(at time.Time) func(*PRStatus) {
	return func(s *PRStatus) { s.MergedAt = at.Format(time.RFC3339) }
}

func by(author string) func(*PRStatus) { return func(s *PRStatus) { s.Author = author } }

// A push to a ready pull request takes its row away in the recompute that
// hears of it; since when it can be decided starts again with the next.
func TestAPushTakesTheMergeAway(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.task("card")
	f.opened("card", 7, "feat-7", "main")
	f.sweepAll()
	first := f.wantState("card", WorkReadyToMerge).Decision
	if first.ID != "merge:acme/widget#7" || first.Verb != "Merge #7" || first.Unblocks == nil {
		t.Fatalf("decision %+v", first)
	}
	f.now = f.now.Add(time.Minute)
	f.linked("card")
	if again := f.wantState("card", WorkReadyToMerge).Decision; !again.Since.Equal(first.Since) {
		t.Errorf("since %s, then %s", first.Since, again.Since)
	}
	_, err := f.db.MarkPRStatusStale(ctx, "acme/widget", "feat-7", f.now)
	f.ok(err)
	f.linked("card")
	if item := f.item("card"); item.Decision != nil || item.Lane == WorkLaneNeedsYou {
		t.Errorf("after a push: %+v", item)
	}
	f.wantLogged("card", "entered merge:acme/widget#7", "left merge:acme/widget#7")
}

// Whose merge it is: an App's or the operator's own pull request is theirs;
// another person's is blocked on that person, the operator having approved;
// one that GitHub merges is on its way.
func TestWhoseMergeItIs(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.operatorIs("Cam")
	f.engine.opts.AppLogins = []string{"legato-author"}
	cards := []string{"own", "app", "bot", "theirs", "auto", "queue", "unknown"}
	f.task(cards...)
	for i, change := range []func(*PRStatus){
		by("cam"), by("legato-author[bot]"), by("dependabot[bot]"),
		func(s *PRStatus) { s.Author, s.ApprovedBy = "alice", []string{"cam"} },
		func(s *PRStatus) { s.Author, s.AutoMerge = "alice", true },
		func(s *PRStatus) { s.Author, s.InMergeQueue = "cam", true },
		by(""),
	} {
		f.opened(cards[i], i+1, fmt.Sprintf("b-%d", i), "main", change)
	}
	f.sweepAll()
	for card, want := range map[string]string{"own": WorkReadyToMerge, "app": WorkReadyToMerge, "bot": WorkReadyToMerge, "theirs": WorkBlocked,
		"auto": WorkLanding, "queue": WorkLanding, "unknown": WorkReadyToMerge} {
		f.wantState(card, want)
	}
	item := f.item("theirs")
	f.wantWaits("theirs", "merged_by acme/widget#4 unmet merge")
	if item.Reason != "Waits for alice to merge #4" || item.Decision != nil {
		t.Errorf("theirs: %s, %+v", item.Reason, item.Decision)
	}
	// Merged, it waits for nobody.
	f.status(4, "merged", "sha-4", f.now, by("alice"))
	f.linked("theirs")
	f.wantState("theirs", WorkDone)
}

// What the operator decided, what left without them, and what they did that
// never was a row.
func TestTheMeasuresOfNeedsYou(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.operatorIs("cam")
	if m, err := f.engine.Measures(ctx, 7); err != nil || m.Entered != 0 || !m.Since.IsZero() || m.DecideSeconds != nil {
		t.Fatalf("before anything: %+v, %v", m, err)
	}
	f.task("plan", "asks", "pr", "gone")
	f.session(store.Execution{ID: "ex-1", TaskID: "plan", ExecutionTaskID: "plan"}, store.ActivityWorking)
	f.session(store.Execution{ID: "ex-2", TaskID: "asks", ExecutionTaskID: "asks"}, store.ActivityWorking)
	at := f.now.Format(time.RFC3339)
	f.exec(`INSERT INTO plans (id, task_id, name, title, status, latest_revision, updated_at) VALUES ('pl-1', 'plan', 'p', 'Do it', 'proposed', 1, ?)`, at)
	f.exec(`INSERT INTO operator_items (id, task_id, attribution_task_id, execution_id, kind, title, created_at) VALUES ('op-1', 'asks', 'asks', 'ex-2', 'question', 'Which?', ?), ('op-2', 'asks', 'asks', 'ex-2', 'question', 'And?', ?)`, at, at)
	f.opened("pr", 7, "feat-7", "main", by("cam"))
	f.opened("gone", 8, "feat-8", "main", by("cam"))
	f.sweepAll()
	f.wantLogged("asks", "entered question:op-1", "entered question:op-2")

	// Ten minutes later: a verdict, an answer, one the agent cleared, a merge,
	// and one that is ready no more.
	f.now = f.now.Add(10 * time.Minute)
	at = f.now.Format(time.RFC3339)
	f.exec(`UPDATE plans SET status = 'approved', approved_at = ?`, at)
	f.exec(`UPDATE operator_items SET status = 'closed', close_reason = 'answered', closed_at = ? WHERE id = 'op-1'`, at)
	f.exec(`UPDATE operator_items SET status = 'closed', close_reason = 'cleared', closed_at = ? WHERE id = 'op-2'`, at)
	f.status(7, "merged", "sha-7", f.now, by("cam"), mergedAt(f.now))
	f.status(8, "open", "sha-9", f.now, by("cam"), func(s *PRStatus) { s.Checks = []PRCheck{{Name: "go", State: CheckPending}} })
	// And what was never a row: an answer between two reads, the operator's
	// merge of what was not ready; not a teammate's, nor auto-merge's.
	f.task("early", "theirs", "itself")
	f.exec(`INSERT INTO operator_items (id, task_id, attribution_task_id, execution_id, kind, title, status, close_reason, closed_at) VALUES ('op-3', 'plan', 'plan', 'ex-1', 'question', 'Quick?', 'closed', 'answered', ?)`, at)
	for i, card := range []string{"early", "theirs", "itself"} {
		f.track(card, card, 20+i)
	}
	f.status(20, "merged", "sha", f.now, by("cam"), mergedAt(f.now))
	f.status(21, "merged", "sha", f.now, by("alice"), mergedAt(f.now))
	f.status(22, "merged", "sha", f.now, by("cam"), mergedAt(f.now), func(s *PRStatus) { s.InMergeQueue = true })
	// One that merged long ago and is read again, and one merged while its
	// card was away, whose decisions are its worker's.
	f.task("old", "away")
	f.track("old", "old", 23)
	f.track("away", "away", 24)
	f.status(23, "merged", "sha", f.now, by("cam"), mergedAt(f.now.AddDate(0, 0, -60)))
	f.status(24, "merged", "sha", f.now, by("cam"), mergedAt(f.now))
	f.exec(`INSERT INTO away_tasks (handoff_id, task_id, worker_instance_id, state, purpose, kind, repo, branch, left_column, created_at, updated_at)
		VALUES ('h-9', 'away', 'w-1', 'away', 'make_change', 'new_branch', 'acme/widget', 'b', 'Doing', ?, ?)`, at, at)
	f.sweepAll()

	f.wantLogged("plan", "entered plan:pl-1@1", "decided plan:pl-1@1")
	f.wantLogged("asks", "entered question:op-1", "entered question:op-2", "decided question:op-1", "left question:op-2")
	f.wantLogged("pr", "entered merge:acme/widget#7", "decided merge:acme/widget#7")
	f.wantLogged("gone", "entered merge:acme/widget#8", "left merge:acme/widget#8")
	m, err := f.engine.Measures(ctx, 7)
	f.ok(err)
	if m.Entered != 5 || m.Decided != 3 || m.WithoutAct != 2 || m.Parked != 0 || m.Unknown != 0 || m.DecideSeconds == nil || *m.DecideSeconds != 600 {
		t.Errorf("measures %+v", m)
	}
	var acts []string
	for _, act := range m.Acts {
		acts = append(acts, act.Decision)
	}
	slices.Sort(acts)
	if m.NeverARow != len(acts) || strings.Join(acts, " ") != "merge:acme/widget#20 question:op-3" {
		t.Errorf("never a row: %d %v", m.NeverARow, acts)
	}
	// An answer typed to the agent is one too, and the newest is first, however
	// its time is written.
	f.exec(`INSERT INTO operator_items (id, task_id, attribution_task_id, execution_id, kind, title, status, close_reason, closed_at) VALUES ('op-4', 'plan', 'plan', 'ex-1', 'question', 'Typed?', 'closed', 'operator_turn', ?)`, f.now.Add(time.Second).Format(time.RFC3339))
	f.exec(`INSERT INTO plans (id, task_id, name, title, status, latest_revision, approved_at) VALUES ('pl-2', 'plan', 'q', 'Late', 'approved', 1, ?)`, f.now.Add(time.Minute).Format("2006-01-02 15:04:05"))
	m, err = f.engine.Measures(ctx, 7)
	f.ok(err)
	if len(m.Acts) != 4 || m.Acts[0].Decision != "plan:pl-2@1" || m.Acts[1].Decision != "question:op-4" {
		t.Errorf("acts %+v", m.Acts)
	}
	// A card that is archived or deleted takes its decision with it.
	f.opened("gone", 8, "feat-8", "main", by("cam"))
	f.sweepAll()
	f.exec(`UPDATE tasks SET archived_at = datetime('now') WHERE id = 'gone'`)
	f.sweepAll()
	f.wantLogged("gone", "entered merge:acme/widget#8", "left merge:acme/widget#8", "entered merge:acme/widget#8", "decided merge:acme/widget#8")
}

// Page 1 of the design in the store, with the 25 items Attention held on 30
// November on its cards: what Attention says is no fact, so there are the
// same four rows, in the same order.
func TestThe25ItemsOfAttentionAddNoRow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.operatorIs("cam")
	cards := []string{"LEG-731", "LEG-730", "CE-8", "PROP-629", "PROP-608", "AG-11041", "ATD-6", "CE-7", "ST-5", "LEG-736", "LEG-734"}
	f.task(cards...)
	ago := func(h float64) time.Time { return f.now.Add(-time.Duration(h * float64(time.Hour))) }
	review := func(s *PRStatus) { s.ReviewDecision, s.MergeState = "REVIEW_REQUIRED", "BLOCKED" }
	open := func(card string, number int, at time.Time, change ...func(*PRStatus)) {
		branch := strings.ToLower(card)
		f.track(card, branch, number)
		change = append(change, func(s *PRStatus) { s.HeadBranch, s.BaseBranch, s.Author = branch, "main", "legato-author[bot]" })
		f.status(number, "open", fmt.Sprintf("sha-%d", number), at, change...)
		f.status(number, "open", fmt.Sprintf("sha-%d", number), f.now, change...)
	}
	open("LEG-731", 511, ago(0.1))
	open("LEG-730", 510, ago(1), func(s *PRStatus) { s.Checks = []PRCheck{{Name: "go", State: CheckFailing}} })
	open("CE-8", 5, ago(1))
	open("AG-11041", 2170, ago(72), review)
	open("ATD-6", 2202, ago(3), review)
	open("PROP-608", 2144, ago(5))
	open("ST-5", 12, ago(1), func(s *PRStatus) { s.Checks = []PRCheck{{Name: "test", State: CheckFailing}} })
	f.declared("LEG-730", WorkPredicateMerged, "acme/widget#511")
	f.declared("CE-8", WorkPredicateMerged, "acme/widget#510")
	f.run("wr-1", "PROP-629", "")
	f.exec(`UPDATE workflow_runs SET status = 'waiting'`)
	loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "PROP-629"}, store.ReviewLoopPR{Number: 2144, AuthorTask: "PROP-608"})
	f.exec(`UPDATE review_loops SET phase = 'stuck', reason = 'passes 4 and 5 each found new blockers' WHERE id = ?`, loop)
	f.idle("PROP-608", "ST-5", "CE-7")
	for _, card := range []string{"LEG-736", "LEG-734"} {
		f.session(store.Execution{ID: "ex-" + card, TaskID: card, ExecutionTaskID: card}, store.ActivityWorking)
	}
	attention := NewAttentionService(f.db, nil)
	signals := []string{AttentionSignalWorkflowReviewStuck, AttentionSignalAgentWaiting, AttentionSignalPRNeedsYou, AttentionSignalWorkflowPaused, AttentionSignalWorkflowManualGate, AttentionSignalOperatorDone}
	for i := range 25 {
		_, err := attention.Upsert(ctx, AttentionInput{SignalKind: signals[i%len(signals)], Producer: "elsewhere", SourceKey: fmt.Sprint(i), SourceRevision: "1", TaskID: cards[i%len(cards)],
			Title: "Usage", Reason: "For information", Category: "agent", Urgency: "normal", Navigation: AttentionNavigation{Kind: "task", Target: cards[i%len(cards)]}})
		f.ok(err)
	}
	f.sweepAll()
	f.sweepAll()
	view, err := f.engine.View(ctx)
	f.ok(err)
	if want := []string{"LEG-731", "PROP-629", "AG-11041", "ATD-6"}; !slices.Equal(view.NeedsYou.Items, want) || !view.NeedsYou.Certain {
		for _, item := range view.Items {
			t.Logf("%s %s by %s (%s), unblocks %d", item.Key, item.State, item.Rule, item.Reason, item.Unblocks.Count)
		}
		t.Errorf("rows %+v, want %v", view.NeedsYou, want)
	}
	held, err := attention.List(ctx, AttentionFilter{})
	if err != nil || len(held) != 25 {
		t.Errorf("Attention holds %d: %v", len(held), err)
	}
}

// With a source past its budget nothing is certain, though there is no row.
func TestNothingIsCertainWhileASourceIsBehind(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	f.task("card")
	f.opened("card", 7, "feat-7", "main", func(s *PRStatus) { s.Checks = []PRCheck{{Name: "go", State: CheckPending}} })
	f.sweepAll()
	view, err := f.engine.View(ctx)
	f.ok(err)
	if view.NeedsYou.Max != 0 || !view.NeedsYou.Certain {
		t.Fatalf("in budget: %+v", view.NeedsYou)
	}
	f.now = f.now.Add(24 * time.Minute)
	f.sweepAll()
	if view, err = f.engine.View(ctx); err != nil || view.NeedsYou.Max != 0 || view.NeedsYou.Certain {
		t.Errorf("behind: %+v, %v", view.NeedsYou, err)
	}
	// A ready one is last known then.
	f.status(7, "open", "sha-7", f.now.Add(-24*time.Minute+time.Second), func(s *PRStatus) { s.HeadBranch = "feat-7" })
	f.sweepAll()
	if view, err = f.engine.View(ctx); err != nil || view.NeedsYou.Min != 0 || view.NeedsYou.Max != 1 || !slices.Equal(view.NeedsYou.MayNeedYou, []string{"card"}) || !view.Items[0].Decision.LastKnown {
		t.Errorf("last known: %+v, %v", view.NeedsYou, err)
	}
}

// Whether GitHub merges a pull request by itself is kept where a read did not
// say, and once it merged.
func TestWhatMergesItselfIsKept(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	read := func(change func(*PRWatch)) PRStatus {
		f.now = f.now.Add(time.Minute)
		w := PRWatch{Number: 7, State: "open", HeadSHA: "sha", Mergeable: "MERGEABLE", MergeState: "CLEAN"}
		change(&w)
		recordPRStatuses(ctx, f.db, nil, "acme/widget", f.now, []PRWatch{w})
		return prStatuses(ctx, f.db, "acme/widget", []int{7})[7]
	}
	read(func(w *PRWatch) { w.MergesRead, w.InMergeQueue = true, true })
	if s := read(func(*PRWatch) {}); !s.InMergeQueue {
		t.Error("a read that did not say took it out of the queue")
	}
	if s := read(func(w *PRWatch) { w.MergesRead = true }); s.InMergeQueue {
		t.Error("a read that said kept it in the queue")
	}
	read(func(w *PRWatch) { w.MergesRead, w.AutoMerge = true, true })
	if s := read(func(w *PRWatch) { w.MergesRead, w.State, w.MergedAt = true, "merged", "2026-11-30T06:00:00Z" }); !s.AutoMerge || s.MergedAt == "" {
		t.Errorf("merged: %+v", s)
	}
}

// Who had a decision go, where its kind alone does not say.
func TestByWhoseActADecisionLeft(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	c := f.engine.compute(nil)
	stuck := WorkDecision{ID: "stuck_review:rl-1", Kind: WorkDecideStuck, Reason: "The review stopped: " + reviewAuthorUntold + ofFeedback}
	loop := func(open bool, outcome string) *WorkFacts {
		return &WorkFacts{TaskID: "card", Loops: []WorkLoopFact{{ID: "rl-1", Owner: "card", Open: open, Outcome: outcome, Phase: ReviewPhaseReady}}}
	}
	want := func(name string, facts *WorkFacts, d WorkDecision, event string) {
		t.Helper()
		if got := c.leftBy(ctx, facts, d); got != event {
			t.Errorf("%s: %s, want %s", name, got, event)
		}
	}
	want("another pass", loop(true, ""), stuck, store.WorkDecisionDecided)
	want("ended", loop(false, ReviewOutcomeEnded), stuck, store.WorkDecisionDecided)
	want("its pull requests merged", loop(false, ReviewOutcomeMerged), stuck, store.WorkDecisionLeft)
	want("gone", &WorkFacts{TaskID: "card"}, stuck, store.WorkDecisionUnknown)
	f.task("card")
	f.run("wr-1", "card", "")
	rl := f.loop(store.ReviewLoop{HostTask: "own-wr-1", RunID: "wr-1"}, store.ReviewLoopPR{Number: 7})
	f.ok(f.db.AddReviewLoopFix(ctx, rl, f.now.Format(time.RFC3339), "Told the author"))
	reconciled := loop(true, "")
	reconciled.Loops[0].ID = rl
	want("the reconciler", reconciled, WorkDecision{ID: "stuck_review:" + rl, Kind: WorkDecideStuck}, store.WorkDecisionLeft)
	want("handed off", &WorkFacts{TaskID: "card", Away: &WorkAwayFact{}}, WorkDecision{ID: "merge:a/b#1", Kind: WorkDecideMerge}, store.WorkDecisionDecided)
	plan := func(id string) WorkDecision { return WorkDecision{ID: "plan:" + id, Kind: WorkDecidePlan} }
	plans := &WorkFacts{TaskID: "card", Plans: []WorkPlanFact{{ID: "p", Status: "approved", Revision: 2}}}
	want("a verdict", plans, plan("p@2"), store.WorkDecisionDecided)
	want("an earlier revision", plans, plan("p@1"), store.WorkDecisionUnknown)
	want("withdrawn", plans, plan("q@1"), store.WorkDecisionLeft)
	want("a swarm's", plans, plan("swarm:card"), store.WorkDecisionUnknown)
}

// A card that its worker is done with stays to be brought home while the
// worker is not reached: last known, so nothing is certain.
func TestBringHomeStandsWhileTheWorkerIsNotReached(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, _ := newAwayFixture(t)
	connections := NewWorkerConnections(f.db, WorkerConnectionsOptions{Now: func() time.Time { return f.now }})
	connections.applyRow(ctx, Worker{InstanceID: "w-1", Name: "box"}, HandoffSummary{HandoffID: "h-1", State: store.HandoffDone})
	f.sweepAll()
	if item := f.wantState("card", WorkNeedsDecision); item.Decision.ID != "bring_home:h-1" || item.Decision.LastKnown {
		t.Fatalf("done: %+v", item.Decision)
	}
	f.exec(`UPDATE workers SET unreachable_since = ?`, f.now.Format(time.RFC3339))
	f.sweepAll()
	if item := f.wantState("card", WorkNeedsDecision); item.Decision.ID != "bring_home:h-1" || !item.Decision.LastKnown {
		t.Errorf("unreachable: %+v", item.Decision)
	}
	view, err := f.engine.View(ctx)
	f.ok(err)
	if view.NeedsYou.Certain || view.NeedsYou.Min != 0 || view.NeedsYou.Max != 1 {
		t.Errorf("rows %+v", view.NeedsYou)
	}
	f.wantLogged("card", "entered bring_home:h-1")
}

// A stall's decision that rests on GitHub is last known once that is behind.
func TestAStallOnGitHubIsLastKnown(t *testing.T) {
	t.Parallel()
	item := WorkItem{Behind: []string{WorkSourceGitHub}, WorkState: WorkState{Decision: &WorkDecision{Kind: WorkDecideStall, GitHub: true}}}
	if !item.lastKnown() {
		t.Error("sure though GitHub is behind")
	}
	if item.Decision = (&WorkDecision{Kind: WorkDecideStall}); item.lastKnown() {
		t.Error("last known though it rests on an agent")
	}
}

// A ready pull request that GitHub is checking again is not ready (LEG-780):
// it is not offered to merge, nor counted ready to merge, until GitHub
// settles again.
func TestARecheckingPullRequestIsNotOfferedToMerge(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("card")
	f.opened("card", 7, "feat-7", "main", func(s *PRStatus) { s.Rechecking = true })
	f.sweepAll()
	item := f.item("card")
	if item.State == WorkReadyToMerge || (item.Decision != nil && strings.HasPrefix(item.Decision.ID, "merge:")) {
		t.Fatalf("a rechecking pull request was offered to merge: %+v", item)
	}
}

// Nor is one with a failing check offered to merge despite it: whether
// GitHub would merge it is not known while it rechecks (LEG-780 review).
// So are its checks when GitHub gave only some of them.
func TestARecheckingPullRequestWithAFailingCheckIsNotOfferedToMergeDespiteIt(t *testing.T) {
	t.Parallel()
	for name, unread := range map[string]bool{"all checks read": false, "checks truncated": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newEngineFixture(t)
			f.task("card")
			f.opened("card", 7, "feat-7", "main", func(s *PRStatus) {
				s.Rechecking, s.ChecksUnread = true, unread
				s.Checks = []PRCheck{{Name: "go", State: CheckFailing, Required: true}}
			})
			f.sweepAll()
			if item := f.item("card"); item.Decision != nil && strings.HasPrefix(item.Decision.ID, "merge:") {
				t.Fatalf("a rechecking pull request was offered to merge despite its failing check: %+v", item.Decision)
			}
		})
	}
}
