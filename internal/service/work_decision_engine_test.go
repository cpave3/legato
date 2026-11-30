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
	f.status(7, "merged", "sha-7", f.now, by("cam"))
	f.status(8, "open", "sha-9", f.now, by("cam"), func(s *PRStatus) { s.Checks = []PRCheck{{Name: "go", State: CheckPending}} })
	// And what was never a row: an answer between two reads, the operator's
	// merge of what was not ready; not a teammate's, nor auto-merge's.
	f.task("early", "theirs", "itself")
	f.exec(`INSERT INTO operator_items (id, task_id, attribution_task_id, execution_id, kind, title, status, close_reason, closed_at) VALUES ('op-3', 'plan', 'plan', 'ex-1', 'question', 'Quick?', 'closed', 'answered', ?)`, at)
	for i, card := range []string{"early", "theirs", "itself"} {
		f.track(card, card, 20+i)
	}
	f.status(20, "merged", "sha", f.now, by("cam"))
	f.status(21, "merged", "sha", f.now, by("alice"))
	f.status(22, "merged", "sha", f.now, by("cam"), func(s *PRStatus) { s.AutoMerge = true })
	f.sweepAll()

	f.wantLogged("plan", "entered plan:pl-1", "decided plan:pl-1")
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
	// A card that is archived or deleted takes its decision with it.
	f.opened("gone", 8, "feat-8", "main", by("cam"))
	f.sweepAll()
	f.exec(`UPDATE tasks SET archived_at = datetime('now') WHERE id = 'gone'`)
	f.sweepAll()
	f.wantLogged("gone", "entered merge:acme/widget#8", "left merge:acme/widget#8", "entered merge:acme/widget#8", "decided merge:acme/widget#8")
}

// The 25 items Attention held on 30 November make no row by themselves: what
// it says of a card is no fact of it.
func TestAttentionsItemsAreNoDecisions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEngineFixture(t)
	attention := NewAttentionService(f.db, nil)
	signals := []string{AttentionSignalWorkflowReviewStuck, AttentionSignalAgentWaiting, AttentionSignalPRNeedsYou, AttentionSignalWorkflowPaused, AttentionSignalWorkflowManualGate}
	for i := range 25 {
		card := fmt.Sprintf("c%d", i)
		f.task(card)
		f.idle(card)
		_, err := attention.Upsert(ctx, AttentionInput{SignalKind: signals[i%len(signals)], Producer: "workflows", SourceKey: card, SourceRevision: "1", TaskID: card,
			Title: "Usage", Reason: "For information", Category: "agent", Urgency: "normal", Navigation: AttentionNavigation{Kind: "task", Target: card}})
		f.ok(err)
	}
	f.sweepAll()
	view, err := f.engine.View(ctx)
	f.ok(err)
	if view.NeedsYou.Max != 0 || !view.NeedsYou.Certain || len(view.Items) != 25 {
		t.Errorf("rows %+v of %d items", view.NeedsYou, len(view.Items))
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
