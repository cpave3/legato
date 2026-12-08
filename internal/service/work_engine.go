package service

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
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
	// workStateLogKept is how long a change of state, and a condition that
	// was cleared, is kept, and workStateLogPrune how often older ones are
	// dropped.
	workStateLogKept  = 90 * 24 * time.Hour
	workStateLogPrune = time.Hour
	// workerChangeEvery is the least time between two changes logged of a
	// card away on a worker.
	workerChangeEvery = time.Minute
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
	// Unblocks are the items that wait for it, worked out as it is served.
	Unblocks WorkUnblocks `json:"unblocks"`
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
// AsOf when every item's facts were last read: the last sweep known of. In a
// process that has heard of none it is when the newest row was written, as
// first found, and every item is behind.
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
	// Declared tells the other processes of the cards whose declared
	// conditions changed here (EventWorkConditionsChanged); nil for nobody.
	Declared func(taskIDs []string)
	// Compare sees every item of each recompute, after it is written, to
	// hold it against what other surfaces say; nil for nothing.
	Compare func(ctx context.Context, computed []WorkComputed)
	// Untied lists the live threads of no work item (WorkLinks.Untied) and
	// Load reads the agents' and the machine's load, for View; nil for none.
	Untied func(context.Context) ([]UntiedThread, error)
	Load   func(context.Context) (AgentLoad, error)
	// Budgets are how old each source's read may be (NewWorkBudgets).
	Budgets WorkBudgets
	// ReeveWakes is reeve.watch.wake (AgentServiceOptions.ReeveWakes).
	ReeveWakes bool
	// ReadPR reads where a pull request stands, and keeps it: asked once of
	// one that is declared, ReadPRWait at most. Nil reads nothing.
	ReadPR     func(ctx context.Context, repo string, number int) error
	ReadPRWait time.Duration
	// ReadPRAgain is how long until a pull request is read again of which
	// GitHub is still working out whether it merges (actReadAgain).
	ReadPRAgain time.Duration
	// StallMultiplier is work.stall_multiplier, read on each recompute;
	// PassTimeout and ReviewSlots are review_passes.pass_timeout and
	// max_concurrent. The zero value of each is the design's: 1, 45 minutes,
	// and no slot known to be free.
	StallMultiplier func(context.Context) float64
	PassTimeout     time.Duration
	ReviewSlots     int
	// AppLogins are the configured logins of Legato's GitHub Apps
	// (github.app_logins), besides those learned.
	AppLogins []string
	// Repositories are the configured ones, and OwnRepo is Legato's own
	// (owner/name), whose pull requests alone running can be told of.
	Repositories []string
	OwnRepo      string
	// Commit is the commit this Legato runs (version.Commit), and Contains
	// says whether a commit of a repository contains another, where that is
	// known: what running is answered from. Nil knows nothing. Contained says
	// it at once, where it is remembered: what a recompute asks, which keeps
	// others waiting; Contains for nil.
	Commit    string
	Contains  func(ctx context.Context, repo, commit, other string) (contains, known bool)
	Contained func(repo, commit, other string) (contains, known bool)
}

// WorkEngine keeps work_items, and serves it.
type WorkEngine struct {
	db   *store.Store
	opts WorkEngineOptions

	// computing keeps recomputes one at a time.
	computing sync.Mutex
	pruned    time.Time

	// unreadLogged is why each item that could not be read was not, as it
	// was logged.
	unreadLogged map[string]string
	// workerLogged is the last change logged of each card away on a worker.
	workerLogged map[string]workerChange

	// actors do what is done about stalls, nil for nobody; healing keeps one
	// sweep's tries at a time.
	actorsMu sync.Mutex
	actors   WorkActors
	healing  sync.Mutex

	times workTimes

	// computes says this process computes (ComputeWhile).
	computes atomic.Pointer[func() bool]

	// actReads are the pull requests that waited presses had read, and when
	// each is due again.
	actReads map[string]time.Time
}

// NewWorkEngine is the engine on db.
func NewWorkEngine(db *store.Store, opts WorkEngineOptions) *WorkEngine {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &WorkEngine{db: db, opts: opts, unreadLogged: map[string]string{}, workerLogged: map[string]workerChange{}, times: workTimes{items: map[string]time.Time{}}}
}

// Linked works out again what a relink concerns (WorkLinks.After).
func (e *WorkEngine) Linked(ctx context.Context, l WorkLinked) {
	var err error
	if l.All {
		err = e.Sweep(ctx, l.Causes...)
	} else {
		err = e.recompute(ctx, l.Cards, l.PRs, l.Causes)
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

// Recompute works out some cards' work items, and those that wait for
// something of theirs; one that is no work item, or gone, loses its row.
func (e *WorkEngine) Recompute(ctx context.Context, cards []string, causes ...string) error {
	return e.recompute(ctx, cards, nil, causes)
}

// recompute is of cards and of what waits for pull requests.
func (e *WorkEngine) recompute(ctx context.Context, cards, prs []string, causes []string) error {
	e.computing.Lock()
	defer e.computing.Unlock()
	cards, err := e.withWaiting(ctx, cards, prs)
	if err != nil || len(cards) == 0 {
		return err
	}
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

// ComputeWhile says when this process is the one that computes: never, for an
// engine that is not told.
func (e *WorkEngine) ComputeWhile(owner func() bool) { e.computes.Store(&owner) }

// WorkOutRead works out again some cards, and those of pull requests, that
// were just read: at once in the process that computes, which another tells.
func (e *WorkEngine) WorkOutRead(ctx context.Context, cards, prs []string) error {
	links, err := e.db.ListWorkLinksOf(ctx, store.WorkLinkPR, prs)
	if err != nil {
		return err
	}
	all := slices.Clone(cards)
	for _, link := range links {
		all = append(all, link.TaskID)
	}
	all = slices.DeleteFunc(all, func(id string) bool { return id == "" })
	slices.Sort(all)
	all = slices.Compact(all)
	if owner := e.computes.Load(); owner != nil && (*owner)() {
		return e.recompute(ctx, all, prs, []string{"refresh"})
	}
	for _, id := range all {
		e.conditionsChanged(id)
	}
	return nil
}

// withWaiting are some cards with those that wait for something of theirs,
// or of the pull requests, and those that wait for these in turn, sorted; and
// with the cards beside them, which may come to wait.
func (e *WorkEngine) withWaiting(ctx context.Context, cards, prs []string) ([]string, error) {
	beside, err := e.db.WorkCardsBeside(ctx, cards)
	if err != nil {
		return nil, err
	}
	rows, err := e.db.ListWaitingWorkItems(ctx)
	if err != nil {
		return nil, err
	}
	waiting, forPRs := whoWaits(rows, prs)
	all := map[string]bool{}
	for next := slices.Concat(cards, beside, forPRs); len(next) > 0; next = next[1:] {
		if id := next[0]; !all[id] {
			all[id] = true
			next = append(next, waiting[id]...)
		}
	}
	return slices.Sorted(maps.Keys(all)), nil
}

// whoWaits are the items that wait for something of each item, and those that
// wait for one of the pull requests.
func whoWaits(rows []store.WorkItemRow, prs []string) (forItem map[string][]string, forPRs []string) {
	forItem = map[string][]string{}
	for _, row := range rows {
		for _, c := range workOfRow(row).Conditions {
			if c.Of != nil {
				forItem[c.Of.TaskID] = append(forItem[c.Of.TaskID], row.TaskID)
			}
			if c.Predicate == WorkPredicateMerged && slices.Contains(prs, c.Target) {
				forPRs = append(forPRs, row.TaskID)
			}
		}
	}
	return forItem, forPRs
}

// workCompute is one recompute: the cards it is of, and the rows those, and
// any others it may drop, have.
type workCompute struct {
	engine *WorkEngine
	now    time.Time
	cause  string
	cards  []string
	before map[string]store.WorkItemRow
	// unread are the cards whose facts could not be read, and why: each
	// keeps its last row.
	unread map[string]error
	// workerLogged are the changes this logs of cards away on a worker.
	workerLogged map[string]workerChange

	computed []WorkComputed
	write    store.WorkItemsWrite
	// acts are what was pressed of decisions, listed before the facts were
	// read, so that none pressed since is dropped by older facts; acted the
	// cards of those that this drops.
	acts  []store.WorkActRow
	acted []string
}

func (e *WorkEngine) compute(causes []string) *workCompute {
	return &workCompute{engine: e, now: e.opts.Now(), cause: strings.Join(slices.Sorted(slices.Values(causes)), ", "), before: map[string]store.WorkItemRow{}, workerLogged: map[string]workerChange{}}
}

// addCard takes in a task that is a card: not a Reeve session, a run's own
// task or a swarm part, which are no work items.
func (c *workCompute) addCard(task *store.WorkTask) {
	if isWorkItem(task) {
		c.cards = append(c.cards, task.ID)
	}
}

func isWorkItem(task *store.WorkTask) bool {
	return task != nil && task.Kind != store.TaskKindReeve && task.Parent == "" && task.OwnRun == ""
}

func (c *workCompute) addRows(rows []store.WorkItemRow) {
	for _, row := range rows {
		c.before[row.TaskID] = row
	}
}

func (c *workCompute) run(ctx context.Context, sweep bool) error {
	// An eval task is no work item (IsEval): one that had a row loses it.
	marks, err := ReadEvalMarks(ctx, c.engine.db)
	if err != nil {
		return err
	}
	c.cards = slices.DeleteFunc(c.cards, func(id string) bool { return marks.IsEval(id) })
	slices.Sort(c.cards)
	facts, err := c.read(ctx)
	if err != nil {
		return err
	}
	for _, id := range c.cards {
		if facts[id] != nil {
			c.derive(ctx, facts[id])
		}
	}
	c.dropGone()
	c.dropActed()
	revision, err := c.engine.db.ApplyWorkItems(ctx, c.write)
	if err != nil {
		return err
	}
	c.keepLogged()
	for i := range c.computed {
		if c.computed[i].Changed {
			c.computed[i].Item.Revision = revision
		}
	}
	read := slices.DeleteFunc(slices.Clone(c.cards), func(id string) bool { return c.unread[id] != nil })
	c.engine.times.take(events.WorkItemsChangedPayload{TaskIDs: read, AsOf: c.now, Sweep: sweep, Unread: slices.Sorted(maps.Keys(c.unread))})
	if c.engine.opts.Compare != nil && len(c.computed) > 0 {
		c.engine.opts.Compare(ctx, c.computed)
	}
	c.tell(revision, sweep)
	return nil
}

// read reads the cards' facts, with what each waits for.
func (c *workCompute) read(ctx context.Context) (map[string]*WorkFacts, error) {
	var err error
	if c.acts, err = c.engine.db.ListWorkActs(ctx); err != nil {
		return nil, err
	}
	facts, unread, err := readWorkFacts(ctx, c.engine.db, c.now, c.engine.opts.ReeveWakes, c.cards)
	if err != nil {
		return nil, err
	}
	c.unread = unread
	c.logUnread()
	c.write.MetAt = c.now
	opts := c.engine.opts
	if opts.Contained != nil {
		opts.Contains = func(_ context.Context, repo, commit, other string) (bool, bool) {
			return opts.Contained(repo, commit, other)
		}
	}
	if c.write.Met, err = readWorkConditions(ctx, c.engine.db, opts, c.now, facts, c.before); err != nil {
		return nil, err
	}
	return facts, c.engine.setClock(ctx, facts, c.before, c.now)
}

// derive works out one item, and writes it when it differs from its row. An
// ephemeral task with nothing live is no work item.
func (c *workCompute) derive(ctx context.Context, f *WorkFacts) {
	state := Derive(*f, c.now)
	if f.Card.Ephemeral && (state.State == WorkDone || state.State == WorkParked) {
		return
	}
	done := WorkComputed{Facts: f, Item: WorkItem{TaskID: f.TaskID, Key: f.Card.Key, Title: f.Card.Title, Column: f.Card.Column,
		WorkState: state, Behind: behindSources(f.Sources(c.now, c.engine.opts.Budgets)), AsOf: c.now.UTC()}}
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
	c.logDerived(ctx, f, before.State, row)
	c.logDecisions(ctx, f, before, state)
	if f.begunSincePark() {
		c.write.Unparked = append(c.write.Unparked, f.TaskID)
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
		if !kept[id] && c.unread[id] == nil {
			c.write.Gone = append(c.write.Gone, id)
			from := row.State
			if last, ofWorker := c.engine.workerLogged[id]; ofWorker {
				from = last.state
			}
			c.log(id, from, "", "")
			for _, d := range loggedDecisions(workOfRow(row).WorkState) {
				c.logDecision(id, "", d, store.WorkDecisionDecided) // its card was archived or deleted
			}
			c.workerLogged[id] = workerChange{}
		}
	}
	slices.Sort(c.write.Gone)
}

// workerChange is the last change the log of states has of a card away on a
// worker, the zero value for one that is not away any more.
type workerChange struct {
	state string
	at    time.Time
}

// logDerived logs a change of state. A card away on a worker has one a
// minute at most, however often the worker changes its mind: what it said
// meanwhile is left out, and where it came to is logged by the first
// recompute after, the next sweep at the latest.
func (c *workCompute) logDerived(ctx context.Context, f *WorkFacts, from string, row store.WorkItemRow) {
	last, ofWorker := c.engine.workerLogged[row.TaskID]
	if f.Away != nil && !ofWorker {
		last, ofWorker = c.lastLogged(ctx, row.TaskID, from), true
	}
	if ofWorker {
		from = last.state
	}
	if f.Away != nil && c.now.Sub(last.at) < workerChangeEvery {
		return
	}
	if from != row.State {
		c.log(row.TaskID, from, row.State, row.Reason)
		last = workerChange{state: row.State, at: c.now}
	}
	if f.Away == nil {
		last = workerChange{}
	}
	if ofWorker {
		c.workerLogged[row.TaskID] = last
	}
}

// lastLogged is the last change the log has of an item, at state from when
// it has none.
func (c *workCompute) lastLogged(ctx context.Context, id, from string) workerChange {
	log, err := c.engine.db.ListWorkStateLog(ctx, id, 1)
	if err != nil || len(log) == 0 {
		return workerChange{state: from}
	}
	return workerChange{state: log[0].ToState, at: storeTime(log[0].At)}
}

// keepLogged keeps the changes of cards away on a worker that were written.
func (c *workCompute) keepLogged() {
	for id, change := range c.workerLogged {
		if change == (workerChange{}) {
			delete(c.engine.workerLogged, id)
		} else {
			c.engine.workerLogged[id] = change
		}
	}
}

func (c *workCompute) log(id, from, to, reason string) {
	c.write.Log = append(c.write.Log, store.WorkStateChange{TaskID: id, FromState: from, ToState: to, Reason: reason, Cause: c.cause, At: c.now.UTC().Format(time.RFC3339)})
}

// tell says what a write changed, and that a sweep ended.
func (c *workCompute) tell(revision int64, sweep bool) {
	p := events.WorkItemsChangedPayload{TaskIDs: slices.Clone(c.write.Gone), Revision: revision, AsOf: c.now.UTC(), Sweep: sweep, Unread: slices.Sorted(maps.Keys(c.unread))}
	p.TaskIDs = append(p.TaskIDs, c.acted...)
	for _, row := range c.write.Changed {
		p.TaskIDs = append(p.TaskIDs, row.TaskID)
	}
	if len(p.TaskIDs) == 0 && !sweep {
		return
	}
	slices.Sort(p.TaskIDs)
	p.TaskIDs = slices.Compact(p.TaskIDs)
	c.engine.publish(LimitWorkItems(p))
}

// publish says it here, and to the other processes.
func (e *WorkEngine) publish(p events.WorkItemsChangedPayload) {
	if e.opts.Bus != nil {
		e.opts.Bus.Publish(events.Event{Type: events.EventWorkItemsChanged, At: e.opts.Now(), Payload: p})
	}
	if e.opts.Tell != nil {
		e.opts.Tell(p)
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
	swept, err := e.lastSweep(ctx)
	if err != nil {
		return WorkItems{}, err
	}
	out := WorkItems{AsOf: swept.At, Revision: revision, Items: make([]WorkItem, 0, len(rows))}
	for _, row := range rows {
		item := e.served(swept, row)
		item.Worker = workers[row.TaskID]
		out.Items = append(out.Items, item)
	}
	acts, err := e.acts(ctx)
	if err != nil {
		return WorkItems{}, err
	}
	addUnblocks(out.Items)
	for i := range out.Items {
		out.Items[i].decided(acts)
	}
	return out, nil
}

// served is a kept row as it is served now.
func (e *WorkEngine) served(swept workSwept, row store.WorkItemRow) WorkItem {
	item := workOfRow(row)
	item.AsOf = e.times.served(row)
	item.Behind = e.behind(swept, item)
	return item
}

// kept is one item as it is served now, without its worker.
func (e *WorkEngine) kept(ctx context.Context, taskID string) (*WorkItem, error) {
	row, err := e.db.GetWorkItem(ctx, taskID)
	if err != nil {
		return nil, err
	}
	swept, err := e.lastSweep(ctx)
	if err != nil {
		return nil, err
	}
	item := e.served(swept, *row)
	return &item, nil
}

// Get is one work item as it is kept; store.ErrNotFound for none.
func (e *WorkEngine) Get(ctx context.Context, taskID string) (*WorkItem, error) {
	item, err := e.kept(ctx, taskID)
	if err != nil {
		return nil, err
	}
	workers, err := e.workersOf(ctx)
	if err != nil {
		return nil, err
	}
	item.Worker = workers[taskID]
	return item, e.join(ctx, item)
}

// join gives one item what is joined as it is served: what waits for it, and
// what was pressed of its decisions.
func (e *WorkEngine) join(ctx context.Context, item *WorkItem) error {
	waiting, err := e.waiting(ctx)
	if err != nil {
		return err
	}
	item.Unblocks = waiting.unblocked(item.TaskID)
	acts, err := e.acts(ctx)
	item.decided(acts)
	return err
}

// waiting is which items wait for what, as they are kept.
func (e *WorkEngine) waiting(ctx context.Context) (*workWaiting, error) {
	rows, err := e.db.ListWaitingWorkItems(ctx)
	items := make([]WorkItem, 0, len(rows))
	for _, row := range rows {
		items = append(items, workOfRow(row))
	}
	return newWorkWaiting(items), err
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
// nil while none was worked out. One that could not be read is an error: the
// main keeps the state it has.
func (e *WorkEngine) Carried(ctx context.Context, taskID string) (*WorkerWork, error) {
	item, err := e.kept(ctx, taskID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &WorkerWork{WorkState: item.WorkState, Behind: item.Behind, AsOf: item.AsOf}, nil
}

// Facts reads a card's facts now, in any process; store.ErrNotFound for one
// that is archived or gone.
func (e *WorkEngine) Facts(ctx context.Context, taskID string) (*WorkFacts, error) {
	facts, unread, err := readWorkFacts(ctx, e.db, e.opts.Now(), e.opts.ReeveWakes, []string{taskID})
	if err != nil {
		return nil, err
	}
	if err := unread[taskID]; err != nil {
		return nil, err
	}
	if facts[taskID] == nil {
		return nil, store.ErrNotFound
	}
	rows, err := e.db.ListWorkItems(ctx, []string{taskID})
	if err != nil {
		return nil, err
	}
	before := map[string]store.WorkItemRow{}
	for _, row := range rows {
		before[row.TaskID] = row
	}
	now := e.opts.Now()
	if _, err = readWorkConditions(ctx, e.db, e.opts, now, facts, before); err != nil {
		return nil, err
	}
	return facts[taskID], e.setClock(ctx, facts, before, now)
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
	now := e.opts.Now()
	swept, err := e.lastSweep(ctx)
	if err != nil {
		return nil, err
	}
	out := workSweptSources(swept.At, swept.Late)
	oldest, err := e.db.OldestPRRead(ctx)
	if err != nil {
		return nil, err
	}
	if oldest != "" {
		out = append(out, e.opts.Budgets.source(WorkSourceGitHub, "", storeTime(oldest), now))
	}
	for _, provider := range []string{"jira", BurnliteIntegration} {
		at, err := e.db.GetInstanceValue(ctx, ticketReadKey(provider))
		if err != nil {
			return nil, err
		}
		if at != "" {
			out = append(out, e.opts.Budgets.source(WorkSourceTickets, provider, storeTime(at), now))
		}
	}
	workers, err := e.workerSources(ctx, now)
	return append(out, workers...), err
}

// workSweptSources are the sources that are read with the facts.
func workSweptSources(at time.Time, behind bool) []WorkSource {
	return []WorkSource{{Name: WorkSourceAgents, ReadAt: at, Behind: behind}, {Name: WorkSourceRuns, ReadAt: at, Behind: behind}}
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
			source := e.opts.Budgets.source(WorkSourceWorker, w.InstanceID, storeTime(strValue(w.LastPullAt)), now)
			source.Behind = source.Behind || w.UnreachableSince != nil || w.RefusedAt != nil
			out = append(out, source)
		}
	}
	return out, nil
}
