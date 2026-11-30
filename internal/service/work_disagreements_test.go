package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// disagreeFixture is an engine whose recomputes are held against the other
// surfaces when a test asks.
type disagreeFixture struct {
	*engineFixture
	log *WorkDisagreements
}

func newDisagreeFixture(t *testing.T) *disagreeFixture {
	t.Helper()
	f := &disagreeFixture{engineFixture: newEngineFixture(t)}
	f.log = NewWorkDisagreements(f.db, func() time.Time { return f.now })
	f.engine.opts.Compare = f.log.Compare
	return f
}

// compare sweeps a minute on, and holds the items against the surfaces.
func (f *disagreeFixture) compare() {
	f.t.Helper()
	f.now = f.now.Add(time.Minute)
	f.sweepAll()
	f.log.compareNow(context.Background())
}

// wantOpen says what each surface that disagrees about a card says.
func (f *disagreeFixture) wantOpen(card string, want map[string]string) {
	f.t.Helper()
	rows, err := f.db.OpenWorkDisagreements(context.Background(), []string{card})
	f.ok(err)
	got := map[string]string{}
	for _, row := range rows {
		got[row.Surface] = row.SurfaceSays
	}
	if len(got) != len(want) {
		f.t.Fatalf("%s: disagreements %v, want %v", card, got, want)
	}
	for surface, says := range want {
		if got[surface] != says {
			f.t.Errorf("%s: %s says %q, want %q", card, surface, got[surface], says)
		}
	}
}

func (f *disagreeFixture) all() []store.WorkDisagreement {
	f.t.Helper()
	rows, err := f.engine.Disagreements(context.Background(), false)
	f.ok(err)
	return rows
}

// A disagreement is recorded once, again only when an answer changes,
// resolved when the two agree, and recorded anew when it returns.
func TestADisagreementIsLoggedOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newDisagreeFixture(t)
	f.task("card", "quiet")
	f.exec(`INSERT INTO plans (id, task_id, title, status) VALUES ('pl-1', 'card', 'The plan', 'proposed')`)
	f.run("wr-1", "card", "")
	f.compare()
	f.wantState("card", WorkNeedsDecision)
	f.wantOpen("card", map[string]string{WorkSurfaceCard: "nothing", WorkSurfaceAttention: "nothing"})
	first := f.all()
	if len(first) != 2 || first[0].ItemSays != WorkNeedsDecision || first[0].Rule != WorkRulePlan || first[0].At != f.now.Format(time.RFC3339) || first[0].Revision != f.list().Items[0].Revision {
		t.Fatalf("logged %+v", first)
	}
	f.compare()
	if again := f.all(); len(again) != 2 {
		t.Fatalf("logged again: %+v", again)
	}

	// Attention catches up, and the board card with it.
	attention := NewAttentionService(f.db, nil)
	raise := func() {
		_, err := attention.Upsert(ctx, AttentionInput{SignalKind: AttentionSignalPlanDecision, Producer: "plans", SourceKey: "pl-1", SourceRevision: "1",
			TaskID: "card", Title: "The plan", Reason: "Decide it", Category: "plan", Urgency: "normal", Navigation: AttentionNavigation{Kind: "plan", Target: "pl-1"}})
		f.ok(err)
	}
	raise()
	f.compare()
	f.wantOpen("card", nil)
	for _, row := range f.all() {
		if row.ResolvedAt != f.now.Format(time.RFC3339) {
			t.Errorf("%+v was not resolved now", row)
		}
	}

	// It returns: a new row. An answer changes: another.
	f.ok(attention.Resolve(ctx, "plans", "pl-1"))
	f.compare()
	if rows := f.all(); len(rows) != 4 {
		t.Fatalf("returned: %+v", rows)
	}
	f.exec(`UPDATE plans SET status = 'approved'`)
	raise()
	f.compare()
	f.wantState("card", WorkBuilding)
	f.wantOpen("card", map[string]string{WorkSurfaceCard: "needs you: plan", WorkSurfaceAttention: "needs you: plan_decision"})
	if rows := f.all(); len(rows) != 6 || rows[0].ItemSays != WorkBuilding {
		t.Fatalf("changed: %+v", rows)
	}
	f.wantOpen("quiet", nil)
}

// What the board card says is its needs-you block, and its agent's waiting.
func TestTheCardsOwnNeedsYouIsCompared(t *testing.T) {
	t.Parallel()
	f := newDisagreeFixture(t)
	f.task("card", "asks")
	f.session(store.Execution{ID: "ex-1", ExecutionTaskID: "card"}, store.ActivityWaiting)
	f.session(store.Execution{ID: "ex-2", ExecutionTaskID: "asks"}, store.ActivityWorking)
	f.exec(`INSERT INTO operator_items (id, task_id, attribution_task_id, execution_id, kind, title) VALUES ('oi-1', 'asks', 'asks', 'ex-2', 'action', 'Rotate the key')`)
	f.compare()
	// The waiting agent: the engine and the card both say needs you, and
	// Attention was told nothing.
	f.wantOpen("card", map[string]string{WorkSurfaceAttention: "nothing"})
	// An action is no decision to the engine; the card's agent shows as
	// waiting at once, and its item once Attention has it.
	f.wantState("asks", WorkBuilding)
	f.wantOpen("asks", map[string]string{WorkSurfaceCard: "needs you: agent"})
	_, err := NewAttentionService(f.db, nil).Upsert(context.Background(), AttentionInput{SignalKind: AttentionSignalOperatorAction, Producer: "operator", SourceKey: "oi-1",
		SourceRevision: "1", TaskID: "asks", Title: "Rotate the key", Reason: "Only you can", Category: "agent", Urgency: "normal", Navigation: AttentionNavigation{Kind: "agent", Target: "asks"}})
	f.ok(err)
	f.compare()
	f.wantOpen("asks", map[string]string{WorkSurfaceCard: "needs you: action, agent", WorkSurfaceAttention: "needs you: operator_action"})
}

type fakeShipping struct {
	loops []ShippingLoop
	err   error
}

func (s fakeShipping) ShippingOf(context.Context, []string) ([]ShippingLoop, error) {
	return s.loops, s.err
}

// Runs and Shipping are asked of their own threads only, and only once this
// process has them.
func TestRunsAndShippingAreCompared(t *testing.T) {
	t.Parallel()
	f := newDisagreeFixture(t)
	f.task("card")
	f.run("wr-1", "card", "")
	f.exec(`UPDATE workflow_runs SET status = 'waiting'`)
	f.exec(`UPDATE workflow_steps SET status = 'waiting_manual'`)
	f.compare()
	f.wantState("card", WorkNeedsDecision)
	attention := map[string]string{WorkSurfaceCard: "nothing", WorkSurfaceAttention: "nothing"}
	f.wantOpen("card", attention)
	// The run says so too.
	f.log.UseRuns(&WorkflowService{store: f.db})
	f.compare()
	f.wantOpen("card", attention)
	// One that does not.
	f.log.UseRuns(quietRuns{})
	f.compare()
	f.wantOpen("card", map[string]string{WorkSurfaceCard: "nothing", WorkSurfaceAttention: "nothing", WorkSurfaceRun: "nothing"})

	f.exec(`UPDATE workflow_runs SET status = 'running'`)
	f.exec(`UPDATE workflow_steps SET status = 'running'`)
	loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "card"}, store.ReviewLoopPR{Number: 7, AuthorTask: "card"})
	f.log.UseShipping(fakeShipping{loops: []ShippingLoop{{LoopID: loop, Phase: ShippingReviewing}}})
	f.compare()
	f.wantOpen("card", nil)
	f.log.UseShipping(fakeShipping{loops: []ShippingLoop{{LoopID: loop, Phase: ShippingHeld, NeedsYou: true}}})
	f.compare()
	f.wantOpen("card", map[string]string{WorkSurfaceShipping: "needs you: held"})
	f.log.UseShipping(fakeShipping{loops: []ShippingLoop{{LoopID: loop, Phase: ShippingWatching, Ready: true}}})
	f.compare()
	f.wantOpen("card", map[string]string{WorkSurfaceShipping: "ready: watching"})

	// A surface that fails leaves what it said, and stops no other.
	f.log.UseShipping(fakeShipping{err: errors.New("the database is locked")})
	f.exec(`INSERT INTO plans (id, task_id, title, status) VALUES ('pl-1', 'card', 'The plan', 'proposed')`)
	f.compare()
	f.wantOpen("card", map[string]string{WorkSurfaceShipping: "ready: watching", WorkSurfaceCard: "nothing", WorkSurfaceAttention: "nothing"})
}

type quietRuns struct{}

func (quietRuns) RunsNeedingAttention(context.Context, []string) (map[string]bool, error) {
	return nil, nil
}

// The disagreements of an item that goes are resolved; those are kept 30
// days.
func TestDisagreementsOfAnItemThatGoesAreResolvedAndKept30Days(t *testing.T) {
	t.Parallel()
	f := newDisagreeFixture(t)
	f.task("card", "other")
	f.exec(`INSERT INTO plans (id, task_id, title, status) VALUES ('pl-1', 'card', 'The plan', 'proposed')`)
	f.run("wr-1", "card", "")
	f.compare()
	f.wantOpen("card", map[string]string{WorkSurfaceCard: "nothing", WorkSurfaceAttention: "nothing"})
	f.exec(`UPDATE tasks SET archived_at = datetime('now') WHERE id = 'card'`)
	f.compare()
	f.wantOpen("card", nil)
	if rows := f.all(); len(rows) != 2 {
		t.Errorf("kept %+v", rows)
	}
	f.now = f.now.Add(30 * 24 * time.Hour)
	f.compare()
	if rows := f.all(); len(rows) != 0 {
		t.Errorf("kept %+v past 30 days", rows)
	}
}

// The comparison runs beside the recompute, once for those of a moment.
func TestTheComparisonWaitsForTheRecomputesOfAMoment(t *testing.T) {
	t.Parallel()
	f := newDisagreeFixture(t)
	f.log.delay = 20 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go f.log.Run(ctx)
	f.task("card")
	f.exec(`INSERT INTO plans (id, task_id, title, status) VALUES ('pl-1', 'card', 'The plan', 'proposed')`)
	f.run("wr-1", "card", "")
	f.sweepAll()
	f.sweepAll()
	f.eventually("no disagreement was logged", func() bool { return len(f.all()) == 2 })
}

// ShippingOf gives the loops asked for as the Shipping page lists them.
func TestShippingOfGivesThePagesLoops(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newLinkFixture(t)
	f.task("card", "other")
	var loops []string
	for i, card := range []string{"card", "other"} {
		run := "wr-" + card
		f.run(run, card, "")
		loops = append(loops, f.loop(store.ReviewLoop{RunID: run, HostTask: "own-" + run, AuthorTask: card}, store.ReviewLoopPR{Number: 7 + i, AuthorTask: card}))
	}
	caller := NewReviewRunCaller(NewReviewPassService(f.db, ReviewPassOptions{}), ReviewRunOptions{})
	page, err := caller.Shipping(ctx)
	f.ok(err)
	got, err := caller.ShippingOf(ctx, loops[1:])
	f.ok(err)
	if len(page.Loops) != 2 || len(got) != 1 || got[0].LoopID != loops[1] || got[0].Phase == "" {
		t.Fatalf("got %+v of %+v", got, page.Loops)
	}
	for _, loop := range page.Loops {
		if loop.LoopID == got[0].LoopID && (loop.Phase != got[0].Phase || loop.NeedsYou != got[0].NeedsYou || loop.Ready != got[0].Ready) {
			t.Errorf("got %+v, the page has %+v", got[0], loop)
		}
	}
}
