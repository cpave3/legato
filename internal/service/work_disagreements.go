package service

import (
	"context"
	"log"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// The disagreement log (LEG-739): while the engine runs in shadow, each
// recomputed item is held against what the surfaces that work out their own
// answer say of it, and every difference is kept with both answers. It reads
// what those surfaces read and changes none of them; it runs beside the
// engine, never in its way. See docs/ai/work-items.md.

// The surfaces (work_disagreements.surface).
const (
	// WorkSurfaceCard is the board card's needs-you (CardNeedsYou, or its
	// agent's own waiting), WorkSurfaceAttention Attention's open needs-you
	// items, WorkSurfaceRun a run's NeedsAttention, and WorkSurfaceShipping
	// what judgeShipping says of a loop.
	WorkSurfaceCard      = "card"
	WorkSurfaceAttention = "attention"
	WorkSurfaceRun       = "run"
	WorkSurfaceShipping  = "shipping"
)

const (
	// workCompareDelay lets the surfaces hear of what the engine computed
	// on, and gathers the recomputes of a moment.
	workCompareDelay = 2 * time.Second
	// workDisagreementsKept is how long a resolved disagreement is kept.
	workDisagreementsKept = 30 * 24 * time.Hour
	// workDisagreementsShown is how many are listed.
	workDisagreementsShown = 500
)

// workSaysNothing is a surface that says nothing waits for the operator.
const workSaysNothing = "nothing"

// WorkRunSurface says which of some runs need the operator
// (WorkflowService).
type WorkRunSurface interface {
	RunsNeedingAttention(ctx context.Context, ids []string) (map[string]bool, error)
}

// WorkShippingSurface is some loops as the Shipping page lists them
// (ReviewRunCaller).
type WorkShippingSurface interface {
	ShippingOf(ctx context.Context, loopIDs []string) ([]ShippingLoop, error)
}

// WorkDisagreements keeps the log.
type WorkDisagreements struct {
	db    *store.Store
	now   func() time.Time
	delay time.Duration
	wake  chan struct{}

	mu       sync.Mutex
	pending  map[string]WorkComputed
	runs     WorkRunSurface
	shipping WorkShippingSurface
}

// NewWorkDisagreements keeps the log in db. now is the clock; time.Now when
// nil.
func NewWorkDisagreements(db *store.Store, now func() time.Time) *WorkDisagreements {
	if now == nil {
		now = time.Now
	}
	return &WorkDisagreements{db: db, now: now, delay: workCompareDelay, wake: make(chan struct{}, 1), pending: map[string]WorkComputed{}}
}

// UseRuns and UseShipping give the surfaces this process has; without one
// its answers are left as they are.
func (d *WorkDisagreements) UseRuns(runs WorkRunSurface) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.runs = runs
}

// UseShipping: see UseRuns.
func (d *WorkDisagreements) UseShipping(shipping WorkShippingSurface) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.shipping = shipping
}

// Compare takes in recomputed items (WorkEngineOptions.Compare), which Run
// holds against the surfaces. It never waits.
func (d *WorkDisagreements) Compare(_ context.Context, computed []WorkComputed) {
	d.mu.Lock()
	for _, c := range computed {
		d.pending[c.Item.TaskID] = c
	}
	d.mu.Unlock()
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// Run compares what Compare takes in, until ctx ends.
func (d *WorkDisagreements) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-d.wake:
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(d.delay):
		}
		d.compareNow(ctx)
	}
}

// compareNow compares the items taken in, logging what went wrong.
func (d *WorkDisagreements) compareNow(ctx context.Context) {
	c := &workComparison{log: d, now: d.now()}
	d.mu.Lock()
	c.items, d.pending = d.pending, map[string]WorkComputed{}
	c.runs, c.shipping = d.runs, d.shipping
	d.mu.Unlock()
	if err := c.run(ctx); err != nil && ctx.Err() == nil {
		log.Printf("work disagreements: %v", err)
	}
}

// workAnswer is what a surface says of an item, and whether that agrees with
// the item's state.
type workAnswer struct {
	says   string
	agrees bool
}

// workComparison is one comparison of some items with every surface.
type workComparison struct {
	log      *WorkDisagreements
	now      time.Time
	items    map[string]WorkComputed
	runs     WorkRunSurface
	shipping WorkShippingSurface

	open     map[[2]string]store.WorkDisagreement
	resolved []int64
	recorded []store.WorkDisagreement
}

func (c *workComparison) run(ctx context.Context) error {
	rows, err := c.log.db.OpenWorkDisagreements(ctx, slices.Sorted(maps.Keys(c.items)))
	if err != nil {
		return err
	}
	c.open = map[[2]string]store.WorkDisagreement{}
	for _, row := range rows {
		c.open[[2]string{row.TaskID, row.Surface}] = row
	}
	for _, surface := range []struct {
		name    string
		answers func(context.Context) (map[string]workAnswer, error)
	}{
		{WorkSurfaceCard, c.cards}, {WorkSurfaceAttention, c.attention}, {WorkSurfaceRun, c.runAnswers}, {WorkSurfaceShipping, c.shippingAnswers},
	} {
		answers, err := surface.answers(ctx)
		if err != nil && ctx.Err() == nil {
			log.Printf("work disagreements: %s: %v", surface.name, err)
		}
		if err == nil && answers != nil {
			c.hold(surface.name, answers)
		}
	}
	if err := c.log.db.ApplyWorkDisagreements(ctx, c.resolved, c.recorded, c.now); err != nil {
		return err
	}
	return c.log.db.SettleWorkDisagreements(ctx, c.now, c.now.Add(-workDisagreementsKept))
}

// hold records where a surface's answers differ from the items', and
// resolves what no longer does. A surface with no answer for an item agrees.
func (c *workComparison) hold(surface string, answers map[string]workAnswer) {
	for _, id := range slices.Sorted(maps.Keys(c.items)) {
		item := c.items[id].Item
		answer, spoke := answers[id]
		old, stands := c.open[[2]string{id, surface}]
		differs := spoke && !answer.agrees
		if differs && stands && old.ItemSays == item.State && old.SurfaceSays == answer.says {
			continue
		}
		if stands {
			c.resolved = append(c.resolved, old.ID)
		}
		if differs {
			c.recorded = append(c.recorded, store.WorkDisagreement{TaskID: id, Surface: surface, ItemSays: item.State, SurfaceSays: answer.says,
				Rule: item.Rule, Revision: item.Revision, At: c.now.UTC().Format(time.RFC3339)})
		}
	}
}

// needsYouAnswer is a surface that says needs you, and why, or nothing.
func needsYouAnswer(item WorkItem, why []string) workAnswer {
	says := workSaysNothing
	if len(why) > 0 {
		says = "needs you: " + strings.Join(why, ", ")
	}
	return workAnswer{says: says, agrees: (len(why) > 0) == (item.Lane == WorkLaneNeedsYou)}
}

// cards is what the board's cards say. An ephemeral task has none, and a
// card away on a worker says what the worker's summary does.
func (c *workComparison) cards(ctx context.Context) (map[string]workAnswer, error) {
	src, err := c.needsYouSources(ctx)
	if err != nil {
		return nil, err
	}
	needs, agents := NeedsYouByTask(src), SummarizeRelatedAgents(src.Agents)
	answers := map[string]workAnswer{}
	for id, computed := range c.items {
		why := cardWhy(needs[id])
		if agents[id].MainState == store.ActivityWaiting {
			why = append(why, "agent")
		}
		if away := computed.Facts.Away; away != nil && away.View == AwayViewNeedsYou {
			why = append(why, "worker")
		}
		if !computed.Facts.Card.Ephemeral {
			answers[id] = needsYouAnswer(computed.Item, why)
		}
	}
	return answers, nil
}

// needsYouSources are the board's (NeedsYouSources), without what says
// nothing of the operator (an interrupted agent).
func (c *workComparison) needsYouSources(ctx context.Context) (NeedsYouSources, error) {
	src := NeedsYouSources{}
	var err error
	if src.Attention, err = NewAttentionService(c.log.db, nil).List(ctx, AttentionFilter{}); err != nil {
		return src, err
	}
	approvals, err := c.log.db.ListApprovals(ctx, store.ApprovalFilter{Status: store.ApprovalPending})
	if err != nil {
		return src, err
	}
	for _, row := range approvals {
		src.Approvals = append(src.Approvals, decodeApproval(row))
	}
	sessions, err := c.log.db.ListAgentSessions(ctx)
	for _, s := range sessions {
		src.Agents = append(src.Agents, AgentSession{TaskID: s.TaskID, CardTaskID: s.TaskID, ExecutionID: s.ExecutionID,
			AttributionTaskID: firstNonEmpty(s.AttributionTaskID, s.TaskID), Slot: s.Slot, AgentKind: s.AgentKind, Status: s.Status,
			Activity: s.Activity, OpenItems: s.OpenItems, OpenDoneItems: s.OpenDoneItems})
	}
	return src, err
}

// cardWhy is why a card's needs-you block says it needs the operator.
func cardWhy(needs *CardNeedsYou) []string {
	if needs == nil {
		return nil
	}
	var why []string
	if needs.Approvals != nil {
		why = append(why, "approval")
	}
	why = append(why, slices.Sorted(maps.Keys(needs.Items))...)
	if needs.Plans != nil {
		why = append(why, "plan")
	}
	for _, slot := range needs.Slots {
		why = append(why, slot.Slot)
	}
	if needs.WaitingAgents > 0 {
		why = append(why, "one of its agents")
	}
	return why
}

// attention is what Attention's open items say: those of the needs-you tier,
// by the work item they are tied to.
func (c *workComparison) attention(ctx context.Context) (map[string]workAnswer, error) {
	items, err := NewAttentionService(c.log.db, nil).List(ctx, AttentionFilter{})
	if err != nil {
		return nil, err
	}
	signals := map[string]string{}
	for _, item := range items {
		if item.Tier == AttentionTierNeedsYou {
			signals[item.ID] = item.SignalKind
		}
	}
	links, err := c.log.db.ListWorkLinksOf(ctx, store.WorkLinkAttention, slices.Collect(maps.Keys(signals)))
	if err != nil {
		return nil, err
	}
	why := map[string][]string{}
	for _, link := range links {
		why[link.TaskID] = append(why[link.TaskID], signals[link.ThreadID])
	}
	answers := map[string]workAnswer{}
	for id, computed := range c.items {
		slices.Sort(why[id])
		answers[id] = needsYouAnswer(computed.Item, slices.Compact(why[id]))
	}
	return answers, nil
}

// runAnswers is what the items' live runs say of themselves. A run speaks of
// its own steps alone: nothing from it denies a question or a ready pull
// request.
func (c *workComparison) runAnswers(ctx context.Context) (map[string]workAnswer, error) {
	if c.runs == nil {
		return nil, nil
	}
	var ids []string
	for _, computed := range c.items {
		ids = append(ids, liveRuns(computed.Facts)...)
	}
	asking, err := c.runs.RunsNeedingAttention(ctx, ids)
	if err != nil {
		return nil, err
	}
	answers := map[string]workAnswer{}
	for id, computed := range c.items {
		runs := liveRuns(computed.Facts)
		if len(runs) == 0 {
			continue
		}
		answer := needsYouAnswer(computed.Item, slices.DeleteFunc(runs, func(run string) bool { return !asking[run] }))
		ofStep := computed.Item.Rule == WorkRuleGate || computed.Item.Rule == WorkRuleManualStep
		answer.agrees = answer.agrees || (answer.says == workSaysNothing && !ofStep)
		answers[id] = answer
	}
	return answers, nil
}

func liveRuns(f *WorkFacts) []string {
	var ids []string
	for _, run := range f.Runs {
		if run.Live {
			ids = append(ids, run.ID)
		}
	}
	return ids
}

// shippingAnswers is what Shipping says of the items' own loops: those open,
// and those approved whose caller waits for the merge.
func (c *workComparison) shippingAnswers(ctx context.Context) (map[string]workAnswer, error) {
	if c.shipping == nil {
		return nil, nil
	}
	owners := c.shownLoops()
	loops, err := c.shipping.ShippingOf(ctx, slices.Sorted(maps.Keys(owners)))
	if err != nil {
		return nil, err
	}
	byItem := map[string][]ShippingLoop{}
	for _, loop := range loops {
		if loop.Phase != ShippingEnded {
			byItem[owners[loop.LoopID]] = append(byItem[owners[loop.LoopID]], loop)
		}
	}
	answers := map[string]workAnswer{}
	for id, loops := range byItem {
		answers[id] = shippingAnswer(c.items[id].Item, loops)
	}
	return answers, nil
}

// shownLoops are the loops Shipping may list as not ended (those open, and
// those approved while a run of the item goes on), with the item each
// belongs to.
func (c *workComparison) shownLoops() map[string]string {
	owners := map[string]string{}
	for id, computed := range c.items {
		waits := len(liveRuns(computed.Facts)) > 0
		for _, loop := range computed.Facts.Loops {
			if loop.Owner == id && (loop.Open || (loop.Approved && waits)) {
				owners[loop.ID] = id
			}
		}
	}
	return owners
}

func shippingAnswer(item WorkItem, loops []ShippingLoop) workAnswer {
	ready, needsYou, phases := true, false, []string{}
	for _, loop := range loops {
		ready, needsYou = ready && loop.Ready, needsYou || loop.NeedsYou
		phases = append(phases, loop.Phase)
	}
	says := strings.Join(phases, ", ")
	switch {
	case needsYou:
		says = "needs you: " + says
	case ready:
		says = "ready: " + says
	}
	return workAnswer{says: says, agrees: shippingAgrees(item, ready, needsYou)}
}

// shippingAgrees: an item whose state is of its review or its merge needs
// Shipping's word for it; of anything else Shipping knows nothing. What
// Shipping says is the operator's must be so.
func shippingAgrees(item WorkItem, ready, needsYou bool) bool {
	switch {
	case item.State == WorkReadyToMerge:
		return ready
	case item.State == WorkNeedsReview || item.Rule == WorkRuleStuckLoop:
		return needsYou
	case ready || needsYou:
		return item.Lane == WorkLaneNeedsYou
	}
	return true
}

// Disagreements lists the newest first, only those that stand for open.
func (e *WorkEngine) Disagreements(ctx context.Context, open bool) ([]store.WorkDisagreement, error) {
	return e.db.ListWorkDisagreements(ctx, open, workDisagreementsShown)
}
