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
	// WorkSurfaceCard is the board card's work, WorkSurfaceRun a run page's
	// decisions (LEG-746) and WorkSurfaceShipping the state Shipping shows of a
	// loop (LEG-747), each read from the engine; WorkSurfaceAttention
	// Attention's open needs-you items.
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

	// work reads what the cards and the run pages show.
	work WorkReader

	mu       sync.Mutex
	pending  map[string]WorkComputed
	shipping WorkShippingSurface
}

// NewWorkDisagreements keeps the log in db. now is the clock; time.Now when
// nil.
func NewWorkDisagreements(db *store.Store, now func() time.Time) *WorkDisagreements {
	if now == nil {
		now = time.Now
	}
	return &WorkDisagreements{db: db, now: now, delay: workCompareDelay, wake: make(chan struct{}, 1), work: NewWorkEngine(db, WorkEngineOptions{Now: now}), pending: map[string]WorkComputed{}}
}

// UseShipping gives the Shipping page's list; without it its answers are left
// as they are.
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
	c.shipping = d.shipping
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

// cards is what the board's cards show: the kept work of each. An ephemeral
// task has no card.
func (c *workComparison) cards(ctx context.Context) (map[string]workAnswer, error) {
	work, err := c.log.work.CardWork(ctx, slices.Collect(maps.Keys(c.items)))
	if err != nil {
		return nil, err
	}
	answers := map[string]workAnswer{}
	for id, computed := range c.items {
		if computed.Facts.Card.Ephemeral {
			continue
		}
		var why []string
		if shown := work[id]; shown != nil && shown.Lane == WorkLaneNeedsYou {
			why = append(why, shown.State)
		}
		answers[id] = needsYouAnswer(computed.Item, why)
	}
	return answers, nil
}

// attention is what Attention's open items say: the decisions they are of each
// item. One that is of none (an alert, a trigger, a teammate's review) says
// nothing of it.
func (c *workComparison) attention(ctx context.Context) (map[string]workAnswer, error) {
	open, err := NewAttentionService(c.log.db, nil).List(ctx, AttentionFilter{})
	if err != nil {
		return nil, err
	}
	decisions, err := c.attentionDecisions(ctx, open)
	if err != nil {
		return nil, err
	}
	answers := map[string]workAnswer{}
	for id, computed := range c.items {
		slices.Sort(decisions[id])
		answer := needsYouAnswer(computed.Item, slices.Compact(decisions[id]))
		if lead := computed.Item.led(); answer.agrees && lead != nil {
			answer.agrees = slices.Contains(decisions[id], workEntryKey(id, computed.Facts.Away != nil, lead))
		}
		answers[id] = answer
	}
	return answers, nil
}

// attentionRecords are the threads of the records that may be decisions, by
// producer.
var attentionRecords = map[string]string{"approvals": store.WorkLinkApproval, OperatorItemsAttentionProducer: store.WorkLinkOperatorItem}

// attentionDecisions are the IDs of the decisions that open items are, by work
// item.
func (c *workComparison) attentionDecisions(ctx context.Context, open []AttentionItem) (map[string][]string, error) {
	decisions, records := map[string][]string{}, map[string][]string{}
	for _, item := range open {
		kind := attentionRecords[item.Producer]
		switch {
		case item.Producer == WorkAttentionProducer && isWorkDecision(item.SignalKind):
			decisions[item.TaskID] = append(decisions[item.TaskID], item.SourceKey)
		case kind != "" && item.asksNow():
			records[kind] = append(records[kind], item.SourceKey)
		}
	}
	for kind, ids := range records {
		links, err := c.log.db.ListWorkLinksOf(ctx, kind, ids)
		if err != nil {
			return nil, err
		}
		for _, link := range links {
			if computed, ok := c.items[link.TaskID]; ok {
				decisions[link.TaskID] = append(decisions[link.TaskID], computed.Item.recordOf(link.ThreadID))
			}
		}
	}
	return decisions, nil
}

// recordOf is the decision of an item that a record is, by the record's ID: as
// an approval, which says so itself, where it is none.
func (item *WorkItem) recordOf(id string) string {
	for _, d := range item.decisions() {
		if item.recorded(&d) && d.On.ID == id {
			return d.ID
		}
	}
	return id
}

// runAnswers is what the pages of the items' live runs show: the decisions
// that are theirs. A run speaks of itself alone: nothing from it denies a
// question or a ready pull request.
func (c *workComparison) runAnswers(ctx context.Context) (map[string]workAnswer, error) {
	var ids []string
	for _, computed := range c.items {
		ids = append(ids, liveRuns(computed.Facts)...)
	}
	shown, err := c.log.work.RunWork(ctx, ids)
	if err != nil {
		return nil, err
	}
	answers := map[string]workAnswer{}
	for id, computed := range c.items {
		runs := liveRuns(computed.Facts)
		if len(runs) == 0 {
			continue
		}
		answer := needsYouAnswer(computed.Item, slices.DeleteFunc(runs, func(run string) bool { return shown[run] == nil || len(shown[run].Decisions) == 0 }))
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

// shippingAnswer is the state the rows show of an item, with their phases: the
// item's, on each, for one that is shown at all.
func shippingAnswer(item WorkItem, loops []ShippingLoop) workAnswer {
	answer := workAnswer{agrees: true}
	var says []string
	for i := range loops {
		state := loops[i].shownState()
		says = append(says, nameOr(state, workSaysNothing)+": "+loops[i].Phase)
		answer.agrees = answer.agrees && loops[i].agrees(item, state)
	}
	answer.says = strings.Join(says, ", ")
	return answer
}

// shownState is the state a loop's row shows, "" for none.
func (l *ShippingLoop) shownState() string {
	if l.Work == nil {
		return ""
	}
	return l.Work.State
}

// agrees says a row, which shows a state, says what the item is.
func (l *ShippingLoop) agrees(item WorkItem, state string) bool {
	ready := item.State == WorkReadyToMerge
	if item.State == WorkParked {
		state = nameOr(state, WorkParked)
	}
	return state == item.State && l.Ready == ready && l.NeedsYou == (item.Lane == WorkLaneNeedsYou && !ready)
}

// Disagreements lists the newest first, only those that stand for open.
func (e *WorkEngine) Disagreements(ctx context.Context, open bool) ([]store.WorkDisagreement, error) {
	return e.db.ListWorkDisagreements(ctx, open, workDisagreementsShown)
}
