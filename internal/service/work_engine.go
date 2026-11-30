package service

import (
	"context"
	"encoding/json"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// The state engine (LEG-739): it reads a work item's facts (work_facts.go),
// asks Derive (work_state.go) what state that is, and keeps the answer in
// work_items. One process computes, the one that serves the broker, after
// its links are right (WorkLinks.After): the cards that events concern, and
// every card in a sweep. Any process serves what is kept; it hears of each
// write, and of each sweep, over IPC (EventWorkItemsChanged).

const (
	// workEngineLate is how old the last sweep may be before the agents'
	// and runs' facts are behind: their budget, from the sweep that is due.
	workEngineLate = 2 * time.Minute
	// workStateLogKept is how long a change of state is kept, and
	// workStateLogPrune how often older ones are dropped.
	workStateLogKept  = 90 * 24 * time.Hour
	workStateLogPrune = time.Hour
)

// WorkItem is a work item and the state it is in.
type WorkItem struct {
	TaskID string `json:"task_id"`
	// Key is the card's ticket key, else its ID.
	Key    string `json:"key"`
	Title  string `json:"title,omitempty"`
	Column string `json:"column,omitempty"`
	WorkState
	// Behind are the sources of its facts past their budgets
	// (WorkSource...): what rests on them is last known.
	Behind []string `json:"behind"`
	// Worker is the worker a card away on one is on, nil for another.
	Worker *WorkItemWorker `json:"worker,omitempty"`
	// Revision is of the write that last changed it; AsOf when its facts
	// were last read, whether or not they changed it.
	Revision int64     `json:"revision"`
	AsOf     time.Time `json:"as_of"`
}

// WorkItemWorker is the worker whose state an item has. AsOf is when the
// worker worked that out, zero for one that sends none.
type WorkItemWorker struct {
	InstanceID string    `json:"instance_id"`
	Name       string    `json:"name"`
	AsOf       time.Time `json:"as_of,omitzero"`
}

// WorkItems is every work item, by task ID. Revision is of the last write;
// AsOf when every item's facts were last read.
type WorkItems struct {
	AsOf     time.Time  `json:"as_of"`
	Revision int64      `json:"revision"`
	Items    []WorkItem `json:"items"`
}

// WorkComputed is one item as a recompute left it: the facts it was worked
// out from, what it was before (nil for a new one), and whether it was
// written.
type WorkComputed struct {
	Facts   *WorkFacts
	Item    WorkItem
	Before  *WorkItem
	Changed bool
}

// WorkEngineOptions configure an engine.
type WorkEngineOptions struct {
	// Now is the clock, whose location says when a day ends; time.Now when
	// nil.
	Now func() time.Time
	// Bus hears EventWorkItemsChanged of each write and sweep; nil for none.
	Bus *events.Bus
	// Tell tells the other processes the same; nil for nobody.
	Tell func(events.WorkItemsChangedPayload)
	// Compare sees every item of each recompute, after it is written, to
	// hold it against what other surfaces say; nil for nothing.
	Compare func(ctx context.Context, computed []WorkComputed)
	// Untied lists the live threads of no work item (WorkLinks.Untied) and
	// Load reads the agents' and the machine's load, for View; nil for none.
	Untied func(context.Context) ([]UntiedThread, error)
	Load   func(context.Context) (AgentLoad, error)
	// ReeveWakes is reeve.watch.wake (AgentServiceOptions.ReeveWakes).
	ReeveWakes bool
}

// WorkEngine keeps work_items, and serves it.
type WorkEngine struct {
	db   *store.Store
	opts WorkEngineOptions

	// computing keeps recomputes one at a time.
	computing sync.Mutex
	pruned    time.Time

	mu sync.Mutex
	// asOf is when every item was last computed, items when one was since.
	asOf  time.Time
	items map[string]time.Time
}

// NewWorkEngine is the engine on db.
func NewWorkEngine(db *store.Store, opts WorkEngineOptions) *WorkEngine {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &WorkEngine{db: db, opts: opts, items: map[string]time.Time{}}
}

// Linked works out again what a relink concerns (WorkLinks.After).
func (e *WorkEngine) Linked(ctx context.Context, l WorkLinked) {
	var err error
	if l.All {
		err = e.Sweep(ctx, l.Causes...)
	} else {
		err = e.Recompute(ctx, l.Cards, l.Causes...)
	}
	if err != nil && ctx.Err() == nil {
		log.Printf("work items: %v", err)
	}
}

// Sweep works out every work item, and drops those whose card is gone.
func (e *WorkEngine) Sweep(ctx context.Context, causes ...string) error {
	e.computing.Lock()
	defer e.computing.Unlock()
	tasks, err := e.db.ListWorkTasks(ctx)
	if err != nil {
		return err
	}
	rows, err := e.db.ListWorkItems(ctx, nil)
	if err != nil {
		return err
	}
	c := e.compute(causes)
	for i := range tasks {
		c.addCard(&tasks[i])
	}
	c.addRows(rows)
	if err := c.run(ctx, true); err != nil {
		return err
	}
	if c.now.Sub(e.pruned) < workStateLogPrune {
		return nil
	}
	e.pruned = c.now
	return e.db.PruneWorkStateLog(ctx, c.now.Add(-workStateLogKept))
}

// Recompute works out some cards' work items; one that is no work item, or
// gone, loses its row.
func (e *WorkEngine) Recompute(ctx context.Context, cards []string, causes ...string) error {
	if len(cards) == 0 {
		return nil
	}
	e.computing.Lock()
	defer e.computing.Unlock()
	c := e.compute(causes)
	for _, id := range cards {
		task, err := e.db.GetWorkTask(ctx, id)
		if err != nil {
			return err
		}
		c.addCard(task)
	}
	rows, err := e.db.ListWorkItems(ctx, cards)
	if err != nil {
		return err
	}
	c.addRows(rows)
	return c.run(ctx, false)
}

// workCompute is one recompute: the cards it is of, and the rows those, and
// any others it may drop, have.
type workCompute struct {
	engine *WorkEngine
	now    time.Time
	cause  string
	cards  []string
	before map[string]store.WorkItemRow

	computed []WorkComputed
	write    store.WorkItemsWrite
}

func (e *WorkEngine) compute(causes []string) *workCompute {
	return &workCompute{engine: e, now: e.opts.Now(), cause: strings.Join(slices.Sorted(slices.Values(causes)), ", "), before: map[string]store.WorkItemRow{}}
}

// addCard takes in a task that is a card: not a Reeve session, a run's own
// task or a swarm part, which are no work items.
func (c *workCompute) addCard(task *store.WorkTask) {
	if task != nil && task.Kind != store.TaskKindReeve && task.Parent == "" && task.OwnRun == "" {
		c.cards = append(c.cards, task.ID)
	}
}

func (c *workCompute) addRows(rows []store.WorkItemRow) {
	for _, row := range rows {
		c.before[row.TaskID] = row
	}
}

func (c *workCompute) run(ctx context.Context, sweep bool) error {
	slices.Sort(c.cards)
	facts, err := readWorkFacts(ctx, c.engine.db, c.now, c.engine.opts.ReeveWakes, c.cards)
	if err != nil {
		return err
	}
	for _, id := range c.cards {
		if facts[id] != nil {
			c.derive(facts[id])
		}
	}
	c.dropGone()
	revision, err := c.engine.db.ApplyWorkItems(ctx, c.write)
	if err != nil {
		return err
	}
	for i := range c.computed {
		if c.computed[i].Changed {
			c.computed[i].Item.Revision = revision
		}
	}
	c.engine.computedAt(c.now, sweep, c.cards)
	if c.engine.opts.Compare != nil && len(c.computed) > 0 {
		c.engine.opts.Compare(ctx, c.computed)
	}
	c.tell(revision, sweep)
	return nil
}

// derive works out one item, and writes it when it differs from its row. An
// ephemeral task with nothing live is no work item.
func (c *workCompute) derive(f *WorkFacts) {
	state := Derive(*f, c.now)
	if f.Card.Ephemeral && (state.State == WorkDone || state.State == WorkParked) {
		return
	}
	done := WorkComputed{Facts: f, Item: WorkItem{TaskID: f.TaskID, Key: f.Card.Key, Title: f.Card.Title, Column: f.Card.Column,
		WorkState: state, Behind: behindSources(f.Sources(c.now)), AsOf: c.now.UTC()}}
	row := rowOfWork(done.Item)
	before, known := c.before[f.TaskID]
	if known {
		item := workOfRow(before)
		done.Before, done.Item.Revision = &item, before.Revision
	}
	done.Changed = !known || before.ResultJSON != row.ResultJSON || before.SourcesJSON != row.SourcesJSON
	if done.Changed {
		c.write.Changed = append(c.write.Changed, row)
	}
	if before.State != row.State {
		c.log(f.TaskID, before.State, row.State, row.Reason)
	}
	c.computed = append(c.computed, done)
}

// dropGone drops the rows of what is no longer a work item.
func (c *workCompute) dropGone() {
	kept := map[string]bool{}
	for _, done := range c.computed {
		kept[done.Item.TaskID] = true
	}
	for id, row := range c.before {
		if !kept[id] {
			c.write.Gone = append(c.write.Gone, id)
			c.log(id, row.State, "", "")
		}
	}
	slices.Sort(c.write.Gone)
}

func (c *workCompute) log(id, from, to, reason string) {
	c.write.Log = append(c.write.Log, store.WorkStateChange{TaskID: id, FromState: from, ToState: to, Reason: reason, Cause: c.cause, At: c.now.UTC().Format(time.RFC3339)})
}

// tell says what a write changed, and that a sweep ended.
func (c *workCompute) tell(revision int64, sweep bool) {
	p := events.WorkItemsChangedPayload{TaskIDs: slices.Clone(c.write.Gone), Revision: revision, AsOf: c.now.UTC(), Sweep: sweep}
	for _, row := range c.write.Changed {
		p.TaskIDs = append(p.TaskIDs, row.TaskID)
	}
	if len(p.TaskIDs) == 0 && !sweep {
		return
	}
	slices.Sort(p.TaskIDs)
	if c.engine.opts.Bus != nil {
		c.engine.opts.Bus.Publish(events.Event{Type: events.EventWorkItemsChanged, At: c.now, Payload: p})
	}
	if c.engine.opts.Tell != nil {
		c.engine.opts.Tell(p)
	}
}

// workResult is an item as result_json keeps it.
type workResult struct {
	Key    string `json:"key"`
	Title  string `json:"title,omitempty"`
	Column string `json:"column,omitempty"`
	WorkState
}

// rowOfWork is an item's row. Its times are the facts' own, which never
// change by being read again.
func rowOfWork(item WorkItem) store.WorkItemRow {
	result, _ := json.Marshal(workResult{Key: item.Key, Title: item.Title, Column: item.Column, WorkState: item.WorkState})
	sources, _ := json.Marshal(item.Behind)
	row := store.WorkItemRow{TaskID: item.TaskID, State: item.State, Lane: item.Lane, Reason: item.Reason, Rule: item.Rule,
		ResultJSON: string(result), AsOf: item.AsOf.Format(time.RFC3339Nano), SourcesJSON: string(sources)}
	if !item.LastProgressAt.IsZero() {
		row.LastProgressAt = item.LastProgressAt.UTC().Format(time.RFC3339)
	}
	return row
}

func workOfRow(row store.WorkItemRow) WorkItem {
	var result workResult
	item := WorkItem{TaskID: row.TaskID, Key: row.TaskID, Revision: row.Revision, AsOf: storeTime(row.AsOf), Behind: []string{}}
	if json.Unmarshal([]byte(row.ResultJSON), &result) != nil {
		item.WorkState = WorkState{State: row.State, Lane: row.Lane, Reason: row.Reason, Rule: row.Rule, Conditions: []WorkCondition{}}
	} else {
		item.Key, item.Title, item.Column, item.WorkState = result.Key, result.Title, result.Column, result.WorkState
	}
	_ = json.Unmarshal([]byte(row.SourcesJSON), &item.Behind)
	return item
}

// computedAt records when items were computed: every one, or some.
func (e *WorkEngine) computedAt(now time.Time, sweep bool, cards []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if sweep {
		if now.After(e.asOf) {
			e.asOf, e.items = now.UTC(), map[string]time.Time{}
		}
		return
	}
	for _, id := range cards {
		e.items[id] = now.UTC()
	}
}

// Heard takes in what the process that computes said: a process that does
// not compute serves its times by it.
func (e *WorkEngine) Heard(p events.WorkItemsChangedPayload) {
	e.computedAt(p.AsOf, p.Sweep, p.TaskIDs)
}

// Watch hears what bus says of the engine's writes, until ctx ends or stop
// is called.
func (e *WorkEngine) Watch(ctx context.Context, bus *events.Bus) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	written := bus.Subscribe(events.EventWorkItemsChanged)
	go func() {
		defer bus.Unsubscribe(written)
		e.hear(ctx, written)
	}()
	return cancel
}

func (e *WorkEngine) hear(ctx context.Context, written <-chan events.Event) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-written:
			p, _ := ev.Payload.(events.WorkItemsChangedPayload)
			e.Heard(p)
		}
	}
}

// AsOf is when every item was last computed, zero before this process did
// or heard.
func (e *WorkEngine) AsOf() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.asOf
}

// asOfItem is when an item was last computed, its row's own time at least.
func (e *WorkEngine) asOfItem(row store.WorkItemRow) time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.MaxFunc([]time.Time{e.asOf, e.items[row.TaskID], storeTime(row.AsOf)}, time.Time.Compare)
}

// List is every work item as it is kept.
func (e *WorkEngine) List(ctx context.Context) (WorkItems, error) {
	rows, err := e.db.ListWorkItems(ctx, nil)
	if err != nil {
		return WorkItems{}, err
	}
	revision, err := e.db.WorkRevision(ctx)
	if err != nil {
		return WorkItems{}, err
	}
	workers, err := e.workersOf(ctx)
	if err != nil {
		return WorkItems{}, err
	}
	out := WorkItems{AsOf: e.AsOf(), Revision: revision, Items: make([]WorkItem, 0, len(rows))}
	heard := !out.AsOf.IsZero()
	for _, row := range rows {
		item := workOfRow(row)
		item.AsOf, item.Worker = e.asOfItem(row), workers[row.TaskID]
		out.Items = append(out.Items, item)
		if !heard && item.AsOf.After(out.AsOf) {
			out.AsOf = item.AsOf
		}
	}
	return out, nil
}

// Get is one work item as it is kept; store.ErrNotFound for none.
func (e *WorkEngine) Get(ctx context.Context, taskID string) (*WorkItem, error) {
	row, err := e.db.GetWorkItem(ctx, taskID)
	if err != nil {
		return nil, err
	}
	workers, err := e.workersOf(ctx)
	if err != nil {
		return nil, err
	}
	item := workOfRow(*row)
	item.AsOf, item.Worker = e.asOfItem(*row), workers[taskID]
	return &item, nil
}

// workersOf are the workers of the cards away on one, by card. They are
// joined as an item is served: a worker says every minute that a state still
// holds, which is no change of the item.
func (e *WorkEngine) workersOf(ctx context.Context) (map[string]*WorkItemWorker, error) {
	away, err := e.db.ListAwayTasks(ctx)
	workers := map[string]*WorkItemWorker{}
	for _, a := range away {
		worker := &WorkItemWorker{InstanceID: a.WorkerInstanceID, Name: firstNonEmpty(a.WorkerName, a.WorkerInstanceID)}
		if work := awayTaskFromRow(a).Work; work != nil {
			worker.AsOf = work.AsOf
		}
		workers[a.TaskID] = worker
	}
	return workers, err
}

// Carried is a card's state as a worker's summary rows carry it to the main,
// nil while none was worked out. A missed sweep leaves its agents and runs
// behind.
func (e *WorkEngine) Carried(ctx context.Context, taskID string) *WorkerWork {
	row, err := e.db.GetWorkItem(ctx, taskID)
	if err != nil {
		return nil
	}
	item := workOfRow(*row)
	work := &WorkerWork{WorkState: item.WorkState, AsOf: e.asOfItem(*row)}
	if e.opts.Now().Sub(work.AsOf) > workEngineLate {
		work.Behind = append(work.Behind, WorkSourceAgents, WorkSourceRuns)
	}
	work.Behind = append(work.Behind, item.Behind...)
	return work
}

// Facts reads a card's facts now, in any process; store.ErrNotFound for one
// that is archived or gone.
func (e *WorkEngine) Facts(ctx context.Context, taskID string) (*WorkFacts, error) {
	facts, err := readWorkFacts(ctx, e.db, e.opts.Now(), e.opts.ReeveWakes, []string{taskID})
	if err != nil {
		return nil, err
	}
	if facts[taskID] == nil {
		return nil, store.ErrNotFound
	}
	return facts[taskID], nil
}

// History is a work item's changes of state, newest first.
func (e *WorkEngine) History(ctx context.Context, taskID string, limit int) ([]store.WorkStateChange, error) {
	return e.db.ListWorkStateLog(ctx, taskID, limit)
}

// Sources are the sources of every item's facts, as they are now: the
// agents and runs as of the last sweep (behind once one is missed), GitHub
// by its oldest read of an open pull request, each provider's tickets, and
// each worker with a card away on it.
func (e *WorkEngine) Sources(ctx context.Context) ([]WorkSource, error) {
	now, asOf := e.opts.Now(), e.AsOf()
	if asOf.IsZero() {
		items, err := e.List(ctx)
		if err != nil {
			return nil, err
		}
		asOf = items.AsOf
	}
	late := now.Sub(asOf) > workEngineLate
	out := []WorkSource{{Name: WorkSourceAgents, ReadAt: asOf, Behind: late}, {Name: WorkSourceRuns, ReadAt: asOf, Behind: late}}
	oldest, err := e.db.OldestPRRead(ctx)
	if err != nil {
		return nil, err
	}
	if oldest != "" {
		out = append(out, workSource(WorkSourceGitHub, "", storeTime(oldest), now))
	}
	for _, provider := range []string{"jira", BurnliteIntegration} {
		at, err := e.db.GetInstanceValue(ctx, ticketReadKey(provider))
		if err != nil {
			return nil, err
		}
		if at != "" {
			out = append(out, workSource(WorkSourceTickets, provider, storeTime(at), now))
		}
	}
	workers, err := e.workerSources(ctx, now)
	return append(out, workers...), err
}

func (e *WorkEngine) workerSources(ctx context.Context, now time.Time) ([]WorkSource, error) {
	away, err := e.db.ListAwayTasks(ctx)
	if err != nil || len(away) == 0 {
		return nil, err
	}
	workers, err := e.db.ListWorkers(ctx)
	if err != nil {
		return nil, err
	}
	var out []WorkSource
	for _, w := range workers {
		if slices.ContainsFunc(away, func(a store.AwayTask) bool { return a.WorkerInstanceID == w.InstanceID }) {
			out = append(out, workSource(WorkSourceWorker, w.InstanceID, storeTime(strValue(w.LastPullAt)), now))
		}
	}
	return out, nil
}
