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
	f.wantOpen("card", map[string]string{WorkSurfaceAttention: "nothing"})
	first := f.all()
	if len(first) != 1 || first[0].ItemSays != WorkNeedsDecision || first[0].Rule != WorkRulePlan || first[0].At != f.now.Format(time.RFC3339) || first[0].Revision != f.list().Items[0].Revision {
		t.Fatalf("logged %+v", first)
	}
	f.compare()
	if again := f.all(); len(again) != 1 {
		t.Fatalf("logged again: %+v", again)
	}

	// Attention catches up.
	attention := NewAttentionService(f.db, nil)
	raise := func() {
		_, err := attention.Upsert(ctx, AttentionInput{SignalKind: AttentionSignalWorkPlan, Producer: WorkAttentionProducer, SourceKey: "plan:pl-1", SourceRevision: "1",
			TaskID: "card", Title: "The plan", Reason: "Decide it", Category: "work", Urgency: "normal", Navigation: AttentionNavigation{Kind: "work_item", Target: "card"}})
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
	f.ok(attention.Resolve(ctx, WorkAttentionProducer, "plan:pl-1"))
	f.compare()
	if rows := f.all(); len(rows) != 2 {
		t.Fatalf("returned: %+v", rows)
	}
	f.exec(`UPDATE plans SET status = 'approved'`)
	raise()
	f.compare()
	f.wantState("card", WorkBuilding)
	f.wantOpen("card", map[string]string{WorkSurfaceAttention: "needs you: plan:pl-1"})
	if rows := f.all(); len(rows) != 3 || rows[0].ItemSays != WorkBuilding {
		t.Fatalf("changed: %+v", rows)
	}
	f.wantOpen("quiet", nil)
}

type fakeShipping struct {
	loops []ShippingLoop
	err   error
}

func (s fakeShipping) ShippingOf(context.Context, []string) ([]ShippingLoop, error) {
	return s.loops, s.err
}

// Shipping is asked of its own loops only, and only once this process has it.
func TestShippingIsCompared(t *testing.T) {
	t.Parallel()
	f := newDisagreeFixture(t)
	f.task("card")
	f.run("wr-1", "card", "")
	f.exec(`UPDATE workflow_runs SET status = 'running'`)
	f.exec(`UPDATE workflow_steps SET status = 'running'`)
	loop := f.loop(store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", AuthorTask: "card"}, store.ReviewLoopPR{Number: 7, AuthorTask: "card"})
	says := func(l ShippingLoop, state, lane string) {
		l.LoopID = loop
		if state != "" {
			l.Work = &CardWork{TaskID: "card", State: state, Lane: lane}
		}
		f.log.UseShipping(fakeShipping{loops: []ShippingLoop{l}})
		f.compare()
	}
	says(ShippingLoop{Phase: ShippingReviewing}, WorkInReview, WorkLaneMoving)
	f.wantOpen("card", nil)
	says(ShippingLoop{Phase: ShippingHeld, NeedsYou: true}, WorkNeedsDecision, WorkLaneNeedsYou)
	f.wantOpen("card", map[string]string{WorkSurfaceShipping: "needs_decision: held"})
	says(ShippingLoop{Phase: ShippingWatching, Ready: true}, WorkReadyToMerge, WorkLaneNeedsYou)
	f.wantOpen("card", map[string]string{WorkSurfaceShipping: "ready_to_merge: watching"})
	// The state alone is not all a row says.
	says(ShippingLoop{Phase: ShippingReviewing, NeedsYou: true}, WorkInReview, WorkLaneMoving)
	f.wantOpen("card", map[string]string{WorkSurfaceShipping: "in_review: reviewing"})
	says(ShippingLoop{Phase: ShippingReviewing}, "", "")
	f.wantOpen("card", map[string]string{WorkSurfaceShipping: "nothing: reviewing"})

	// A surface that fails leaves what it said, and stops no other.
	f.log.UseShipping(fakeShipping{err: errors.New("the database is locked")})
	f.exec(`INSERT INTO plans (id, task_id, title, status) VALUES ('pl-1', 'card', 'The plan', 'proposed')`)
	f.compare()
	f.wantOpen("card", map[string]string{WorkSurfaceShipping: "nothing: reviewing", WorkSurfaceAttention: "nothing"})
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
	f.wantOpen("card", map[string]string{WorkSurfaceAttention: "nothing"})
	f.exec(`UPDATE tasks SET archived_at = datetime('now') WHERE id = 'card'`)
	f.compare()
	f.wantOpen("card", nil)
	if rows := f.all(); len(rows) != 1 {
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
	f.eventually("no disagreement was logged", func() bool { return len(f.all()) == 1 })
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
