package service

import (
	"context"
	"log"
	"slices"
	"strconv"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// Links (LEG-737): which one work item each thread of work belongs to. The
// work item is a card (tasks.id); a thread is a run, a review loop, a pull
// request, an agent, a brief, an Attention item, an approval, an operator
// item, a handoff, a clone or a plan. This file is the one owner order, and
// the one that reads a source's key to say whose work something is. A few
// readers still pick among a loop's tasks themselves and have yet to ask
// it: reviewUsage (token_usage_spans.go), briefCard (review_brief_step.go)
// and briefAskTarget (review_brief_queue.go).
//
// WorkLinks keeps the answers in work_links (Sweep, Relink), for what asks
// the other way round: a card's threads, and those tied to no work
// (Untied). What needs one thread's owner now, in any process, asks the
// rules themselves (workOwners), so it never waits for a sweep.

// The rules that decide a thread's owner (work_links.via).
const (
	// A loop: its author's task, its linked task, its host's.
	WorkViaAuthorTask = "author_task"
	WorkViaLinkedTask = "linked_task"
	WorkViaHostTask   = "host_task"
	// A pull request: its layer's author in an open loop, the card that
	// tracks its branch, owner lookup, its open loop's owner.
	WorkViaLayerAuthor = "layer_author"
	WorkViaBranch      = "branch"
	WorkViaLookup      = "lookup"
	WorkViaLoop        = "loop"
	// A run: the card it is related to, its task when that is a card, the
	// card its newest step worked on, a run above it.
	WorkViaRelatedTask = "related_task"
	WorkViaTask        = "task"
	WorkViaAttempt     = "attempt"
	WorkViaParentRun   = "parent_run"
	// An agent: the task its execution concerns, its own task, its run.
	WorkViaAttribution = "attribution"
	WorkViaRun         = "run"
	// Anything else: its task, or the thread it names.
	WorkViaExecution = "execution"
	WorkViaSource    = "source"
)

// WorkPRID is a pull request's thread ID: owner/name#number, lower case.
func WorkPRID(repo string, number int) string {
	return strings.ToLower(strings.TrimSpace(repo)) + "#" + strconv.Itoa(number)
}

// parseWorkPRID is the pull request such an ID names.
func parseWorkPRID(id string) (repo string, number int, ok bool) {
	i := strings.LastIndex(id, "#")
	if i < 0 {
		return "", 0, false
	}
	n, err := strconv.ParseInt(id[i+1:], 10, 32) // GitHub's numbers are no larger
	return id[:i], int(n), err == nil && n > 0
}

// threadKey names a thread: its kind (store.WorkLink*) and its ID.
type threadKey struct {
	Kind, ID string
}

// threadTask is the kind of a key that names a task, which is no thread.
const threadTask = "task"

// workOwner is whose work a thread is: the card, "" for none, and the rule
// that said so. Named is the task the rule names, before it folds into its
// card: the place an agent of the thread is.
type workOwner struct {
	Task, Named, Via string
}

// workOwners is the owner order over one read of the store: what it reads
// it remembers, so make one for each question or sweep. The first error
// stays (err) and makes every later answer none.
type workOwners struct {
	db  *store.Store
	err error

	tasks    map[string]*store.WorkTask
	runs     map[string]*store.WorkRun
	cards    map[string][]string
	loops    map[string]*store.WorkLoop
	agents   map[string]*store.WorkAgent
	refs     map[threadKey]*store.WorkRef
	repos    map[string][]store.Task
	runOwner map[string]*workOwner // nil while it is worked out
	choices  map[threadKey]string  // nil until it is read
	// all says every task, run and loop has been read, allRefs every ref.
	all, allRefs bool
	// resolving are the refs being worked out, outermost first, for the
	// cycle guard; cycles the cycles already warned of.
	resolving []threadKey
	cycles    map[string]bool
	warn      func(format string, args ...any)
}

func newWorkOwners(db *store.Store) *workOwners {
	return &workOwners{db: db, tasks: map[string]*store.WorkTask{}, runs: map[string]*store.WorkRun{},
		cards: map[string][]string{}, loops: map[string]*store.WorkLoop{}, agents: map[string]*store.WorkAgent{},
		refs: map[threadKey]*store.WorkRef{}, repos: map[string][]store.Task{}, runOwner: map[string]*workOwner{},
		cycles: map[string]bool{}, warn: log.Printf}
}

func (o *workOwners) failed(err error) bool {
	if o.err == nil {
		o.err = err
	}
	return o.err != nil
}

// readAll reads every task, run and loop at once, for a sweep.
func (o *workOwners) readAll(ctx context.Context) {
	tasks, err := o.db.ListWorkTasks(ctx)
	if o.failed(err) {
		return
	}
	for i := range tasks {
		o.tasks[tasks[i].ID] = &tasks[i]
	}
	runs, err := o.db.ListWorkRuns(ctx)
	if o.failed(err) {
		return
	}
	o.addRuns(runs)
	cards, err := o.db.ListWorkRunCards(ctx, nil)
	if o.failed(err) {
		return
	}
	o.addCards(cards)
	loops, err := o.db.ListWorkLoops(ctx)
	if o.failed(err) {
		return
	}
	o.addLoops(loops)
	o.all = true
}

// addRuns, addLoops and addRefs remember copies, never pointers into the
// caller's slice, which the caller may reorder after (LEG-955).
func (o *workOwners) addRuns(runs []store.WorkRun) {
	for _, run := range runs {
		if _, known := o.runs[run.ID]; !known {
			o.runs[run.ID] = &run
		}
	}
}

func (o *workOwners) addCards(cards []store.WorkRunCard) {
	for _, c := range cards {
		if !slices.Contains(o.cards[c.RunID], c.TaskID) {
			o.cards[c.RunID] = append(o.cards[c.RunID], c.TaskID)
		}
	}
}

func (o *workOwners) addLoops(loops []store.WorkLoop) {
	for _, loop := range loops {
		o.loops[loop.ID] = &loop
	}
}

// readRuns reads the given runs, and every run above and below them.
func (o *workOwners) readRuns(ctx context.Context, ids []string) []store.WorkRun {
	runs, err := o.db.ListWorkRunLines(ctx, ids)
	if o.failed(err) {
		return nil
	}
	fresh := []string{}
	for _, run := range runs {
		if _, known := o.runs[run.ID]; !known {
			fresh = append(fresh, run.ID)
		}
	}
	o.addRuns(runs)
	if len(fresh) == 0 {
		return runs
	}
	cards, err := o.db.ListWorkRunCards(ctx, fresh)
	if o.failed(err) {
		return nil
	}
	o.addCards(cards)
	return runs
}

// taskRow is a task, or nil for one that does not exist.
func (o *workOwners) taskRow(ctx context.Context, id string) *store.WorkTask {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil
	}
	if task, read := o.tasks[id]; read || o.all {
		return task
	}
	task, err := o.db.GetWorkTask(ctx, id)
	if o.failed(err) {
		return nil
	}
	o.tasks[id] = task
	return task
}

// task is the card a task is part of, "" for none: a swarm part is its
// parent's, a run's own task its run's, an ephemeral task its own. A Reeve
// session's task, and one that is gone, are no work.
func (o *workOwners) task(ctx context.Context, id string) string {
	var line []string
	for {
		row := o.taskRow(ctx, id)
		switch {
		case row == nil || row.Kind == store.TaskKindReeve:
			return ""
		case row.Parent != "":
			if slices.Contains(line, row.ID) {
				o.cycle(threadTask, append(line, row.ID))
				return ""
			}
			line = append(line, row.ID)
			id = row.Parent
			continue
		case row.OwnRun != "":
			return o.run(ctx, row.OwnRun).Task
		}
		return row.ID
	}
}

// cycle warns, once for each, of a cycle the rules met, which they resolve
// to no owner.
func (o *workOwners) cycle(kind string, keys []string) {
	named := kind + " cycle: " + strings.Join(keys, " → ")
	if !o.cycles[named] {
		o.cycles[named] = true
		o.warn("links: %s; no owner", named)
	}
}

// named is the owner a rule finds in a task, none when the task is no
// work's.
func (o *workOwners) named(ctx context.Context, via, id string) workOwner {
	if card := o.task(ctx, id); card != "" {
		return workOwner{Task: card, Named: strings.TrimSpace(id), Via: via}
	}
	return workOwner{}
}

func (o *workOwners) runRow(ctx context.Context, id string) *store.WorkRun {
	if id == "" {
		return nil
	}
	if run, read := o.runs[id]; read || o.all {
		return run
	}
	o.readRuns(ctx, []string{id})
	if _, read := o.runs[id]; !read {
		o.runs[id] = nil
	}
	return o.runs[id]
}

// run is a run's owner: the card it names, else the one the nearest run
// above it names. Nothing comes from the runs below it or beside it: an
// orchestrator that starts runs for several cards is no one card's.
func (o *workOwners) run(ctx context.Context, id string) workOwner {
	if found, read := o.runOwner[id]; read {
		if found == nil {
			return workOwner{} // asked by what it asks
		}
		return *found
	}
	o.runOwner[id] = nil
	owner := o.workOutRun(ctx, id)
	o.runOwner[id] = &owner
	return owner
}

// workRunDepth bounds how far up a run's parents are followed.
const workRunDepth = 64

func (o *workOwners) workOutRun(ctx context.Context, id string) workOwner {
	if owner := o.upTheLine(ctx, id, o.runNames); owner.Task != "" {
		return owner
	}
	return o.upTheLine(ctx, id, func(ctx context.Context, run *store.WorkRun) workOwner {
		return o.chosen(ctx, store.WorkLinkRun, run.ID)
	})
}

// upTheLine is what a rule finds in a run, or the nearest run above it.
func (o *workOwners) upTheLine(ctx context.Context, id string, rule func(context.Context, *store.WorkRun) workOwner) workOwner {
	run := o.runRow(ctx, id)
	for depth := 0; run != nil && depth < workRunDepth; depth++ {
		if owner := rule(ctx, run); owner.Task != "" {
			if depth > 0 {
				owner.Via = WorkViaParentRun
			}
			return owner
		}
		run = o.runRow(ctx, run.ParentRunID)
	}
	return workOwner{}
}

// runNames is the card a run itself names: the one it is related to, its
// task when that is a card and not the run's own, else the card its newest
// step worked on.
func (o *workOwners) runNames(ctx context.Context, run *store.WorkRun) workOwner {
	if owner := o.named(ctx, WorkViaRelatedTask, run.RelatedTaskID); owner.Task != "" {
		return owner
	}
	if row := o.taskRow(ctx, run.TaskID); row != nil && row.OwnRun == "" {
		if owner := o.named(ctx, WorkViaTask, run.TaskID); owner.Task != "" {
			return owner
		}
	}
	for _, card := range o.cards[run.ID] {
		if row := o.taskRow(ctx, card); row == nil || row.Ephemeral {
			continue
		}
		if owner := o.named(ctx, WorkViaAttempt, card); owner.Task != "" {
			return owner
		}
	}
	return workOwner{}
}

// loop is a review loop's owner: its author's task, else its linked task,
// else the task that hosts it.
func (o *workOwners) loop(ctx context.Context, author, linked, host string) workOwner {
	for _, rule := range []struct{ via, task string }{{WorkViaAuthorTask, author}, {WorkViaLinkedTask, linked}, {WorkViaHostTask, host}} {
		if owner := o.named(ctx, rule.via, rule.task); owner.Task != "" {
			return owner
		}
	}
	return workOwner{}
}

// loopOrChosen is a loop's owner, else the card chosen for it.
func (o *workOwners) loopOrChosen(ctx context.Context, id, author, linked, host string) workOwner {
	if owner := o.loop(ctx, author, linked, host); owner.Task != "" {
		return owner
	}
	return o.chosen(ctx, store.WorkLinkLoop, id)
}

// reviewLoop is the owner of a loop record.
func (o *workOwners) reviewLoop(ctx context.Context, l *store.ReviewLoop) workOwner {
	return o.loopOrChosen(ctx, l.ID, l.AuthorTask, l.LinkedTask, l.HostTask)
}

func (o *workOwners) loopByID(ctx context.Context, id string) workOwner {
	if id == "" {
		return workOwner{}
	}
	l, read := o.loops[id]
	if !read && !o.all {
		loops, err := o.db.ListWorkLoopsByID(ctx, []string{id})
		if o.failed(err) {
			return workOwner{}
		}
		o.loops[id] = nil
		o.addLoops(loops)
		l = o.loops[id]
	}
	if l == nil {
		return workOwner{}
	}
	return o.loopOrChosen(ctx, l.ID, l.AuthorTask, l.LinkedTask, l.HostTask)
}

// pr is a pull request's owner, from every place that names it: its layer's
// author in an open loop, else the card that tracks its branch, else owner
// lookup, else the owner of its loop, open or approved with a caller that
// waits for the merge. Any other closed loop ties nothing to itself.
func (o *workOwners) pr(ctx context.Context, places []store.WorkPR) workOwner {
	for _, rule := range []func(context.Context, []store.WorkPR) workOwner{o.prLayer, o.prBranch, o.prLookup, o.prLoop} {
		if owner := rule(ctx, places); owner.Task != "" {
			return owner
		}
	}
	return workOwner{}
}

// prLayer is the author of its layer in an open loop.
func (o *workOwners) prLayer(ctx context.Context, places []store.WorkPR) workOwner {
	for _, place := range openLoopPlaces(places) {
		if owner := o.named(ctx, WorkViaLayerAuthor, place.AuthorTask); owner.Task != "" {
			return owner
		}
	}
	return workOwner{}
}

// prBranch is the card that tracks its branch.
func (o *workOwners) prBranch(ctx context.Context, places []store.WorkPR) workOwner {
	return o.firstNamed(ctx, WorkViaBranch, trackedBy(places))
}

// prLookup is the card owner lookup gives.
func (o *workOwners) prLookup(ctx context.Context, places []store.WorkPR) workOwner {
	return o.firstNamed(ctx, WorkViaLookup, o.lookup(ctx, places))
}

// prLoop is the owner of its open loop, else of one that a caller waits for.
func (o *workOwners) prLoop(ctx context.Context, places []store.WorkPR) workOwner {
	awaited := slices.DeleteFunc(slices.Clone(places), func(place store.WorkPR) bool { return !place.LoopAwaited })
	for _, place := range append(openLoopPlaces(places), awaited...) {
		if owner := o.loopByID(ctx, place.LoopID); owner.Task != "" {
			owner.Via = WorkViaLoop
			return owner
		}
	}
	return workOwner{}
}

// firstNamed is the first of the tasks that is work.
func (o *workOwners) firstNamed(ctx context.Context, via string, ids []string) workOwner {
	for _, id := range ids {
		if owner := o.named(ctx, via, id); owner.Task != "" {
			return owner
		}
	}
	return workOwner{}
}

// openLoopPlaces are the places that are a layer of an open loop.
func openLoopPlaces(places []store.WorkPR) []store.WorkPR {
	var open []store.WorkPR
	for _, place := range places {
		if place.LoopID != "" && place.LoopOpen {
			open = append(open, place)
		}
	}
	return open
}

// trackedBy are the cards whose tracked branches name a pull request, by ID.
func trackedBy(places []store.WorkPR) []string {
	var ids []string
	for _, place := range places {
		if place.Tracked && !place.Archived && place.TaskID != "" && !slices.Contains(ids, place.TaskID) {
			ids = append(ids, place.TaskID)
		}
	}
	slices.Sort(ids)
	return ids
}

// lookup are the cards owner lookup gives a pull request, best first.
func (o *workOwners) lookup(ctx context.Context, places []store.WorkPR) []string {
	q := OwnerQuery{Repo: places[0].Repo, PR: places[0].Number}
	for _, place := range places {
		if q.Branch == "" {
			q.Branch = place.Branch
		}
	}
	tasks, read := o.repos[q.Repo]
	if !read {
		var err error
		if tasks, err = o.db.ListTasksForRepository(ctx, q.Repo); o.failed(err) {
			return nil
		}
		o.repos[q.Repo] = tasks
	}
	matches, err := NewOwnerLookupService(o.db, nil, "").lookupIn(ctx, tasks, q)
	if o.failed(err) {
		return nil
	}
	ids := make([]string, 0, len(matches))
	for _, match := range matches {
		ids = append(ids, match.Task.ID)
	}
	return ids
}

// agent is an agent's owner: the task its execution concerns, else its own
// task, else its run's owner. A workflow agent's ephemeral task is its
// run's before its own.
func (o *workOwners) agent(ctx context.Context, a *store.WorkAgent) workOwner {
	if owner := o.named(ctx, WorkViaAttribution, a.TaskID); owner.Task != "" {
		return owner
	}
	own := func() workOwner { return o.named(ctx, WorkViaTask, a.ExecutionTaskID) }
	ofRun := func() workOwner {
		owner := o.run(ctx, a.RunID)
		if owner.Task != "" {
			owner.Via = WorkViaRun
		}
		return owner
	}
	rules := []func() workOwner{own, ofRun}
	if row := o.taskRow(ctx, a.ExecutionTaskID); row != nil && row.Ephemeral {
		rules = []func() workOwner{ofRun, own}
	}
	for _, rule := range rules {
		if owner := rule(); owner.Task != "" {
			return owner
		}
	}
	return o.chosen(ctx, store.WorkLinkAgent, a.ExecutionID)
}

// prByID is the owner of a pull request (WorkPRID).
func (o *workOwners) prByID(ctx context.Context, id string) workOwner {
	places, err := o.db.ListWorkPRsByID(ctx, []string{id})
	if o.failed(err) || len(places) == 0 {
		return workOwner{}
	}
	return o.pr(ctx, places)
}

func (o *workOwners) agentByID(ctx context.Context, executionID string) workOwner {
	if executionID == "" {
		return workOwner{}
	}
	a, read := o.agents[executionID]
	if !read {
		var err error
		if a, err = o.db.GetWorkAgent(ctx, executionID); o.failed(err) {
			return workOwner{}
		}
		o.agents[executionID] = a
	}
	if a == nil {
		return workOwner{}
	}
	return o.agent(ctx, a)
}

// ref is the owner of a thread that names its work: its task, else the
// owner of the loop, run or execution it names, or of what its source's key
// names.
func (o *workOwners) ref(ctx context.Context, r *store.WorkRef) workOwner {
	if owner := o.named(ctx, WorkViaTask, r.TaskID); owner.Task != "" {
		return owner
	}
	if owner := o.loopByID(ctx, r.LoopID); owner.Task != "" {
		owner.Via = WorkViaLoop
		return owner
	}
	if owner := o.run(ctx, r.RunID); owner.Task != "" {
		owner.Via = WorkViaRun
		return owner
	}
	if owner := o.agentByID(ctx, r.ExecutionID); owner.Task != "" {
		owner.Via = WorkViaExecution
		return owner
	}
	if owner := o.named(ctx, WorkViaTask, r.OtherTaskID); owner.Task != "" {
		return owner
	}
	owner := o.source(ctx, r)
	if owner.Task != "" {
		owner.Via = WorkViaSource
	}
	return owner
}

// source is the owner of what an Attention item's or approval's source key
// names.
func (o *workOwners) source(ctx context.Context, r *store.WorkRef) workOwner {
	key := sourceNames(r)
	switch key.Kind {
	case threadTask:
		return o.named(ctx, WorkViaTask, key.ID)
	case store.WorkLinkRun:
		return o.run(ctx, key.ID)
	case store.WorkLinkAgent:
		return o.agentByID(ctx, key.ID)
	case "":
		return workOwner{}
	}
	return o.refByID(ctx, key)
}

// sourceKeyRule is what a source's keys name: the kind, and which part of the
// key, split at sep ("" for all of it), is the ID.
type sourceKeyRule struct {
	kind, sep string
	part      int
}

var (
	attentionKeyRules = map[string]sourceKeyRule{
		"workflows":                       {store.WorkLinkRun, ":", 0},
		"agents":                          {kind: store.WorkLinkAgent},
		"engram":                          {store.WorkLinkAgent, ":", 1},
		CredentialSocketAttentionProducer: {store.WorkLinkAgent, ":", 1},
		ManagedHookAttentionProducer:      {store.WorkLinkAgent, ":", 1},
		ReviewPromptAttentionProducer:     {threadTask, ":", 0},
		"approvals":                       {kind: store.WorkLinkApproval},
		"plans":                           {kind: store.WorkLinkPlan},
		OperatorItemsAttentionProducer:    {kind: store.WorkLinkOperatorItem},
		HandoffAttentionProducer:          {kind: store.WorkLinkHandoff},
	}
	approvalKeyRules = map[string]sourceKeyRule{
		ApprovalSourceAgentPermission: {store.WorkLinkAgent, "/", 0},
		ApprovalSourceAgentQuestion:   {store.WorkLinkAgent, "/", 0},
		ApprovalSourceCredential:      {store.WorkLinkAgent, "/", 0},
	}
)

// sourceNames is the thread or task an Attention item's or approval's source
// key names, zero for none. This is the one place a source's key is read.
func sourceNames(r *store.WorkRef) threadKey {
	var rule sourceKeyRule
	switch r.Kind {
	case store.WorkLinkAttention:
		rule = attentionKeyRules[r.Source]
	case store.WorkLinkApproval:
		rule = approvalKeyRules[r.Source]
	}
	if rule.kind == "" {
		return threadKey{}
	}
	if rule.sep == "" {
		return threadKey{rule.kind, r.SourceKey}
	}
	parts := strings.Split(r.SourceKey, rule.sep)
	if rule.part >= len(parts) {
		return threadKey{}
	}
	return threadKey{rule.kind, parts[rule.part]}
}

func (o *workOwners) refByID(ctx context.Context, key threadKey) workOwner {
	if at := slices.Index(o.resolving, key); at >= 0 {
		var keys []string
		for _, k := range append(o.resolving[at:], key) {
			keys = append(keys, k.Kind+" "+k.ID)
		}
		o.cycle("source key", keys)
		return workOwner{}
	}
	r, read := o.refs[key]
	if !read && !o.allRefs {
		var err error
		if r, err = o.db.GetWorkRef(ctx, key.Kind, key.ID); o.failed(err) {
			return workOwner{}
		}
		o.refs[key] = r
	}
	if r == nil {
		return workOwner{}
	}
	o.resolving = append(o.resolving, key)
	defer func() { o.resolving = o.resolving[:len(o.resolving)-1] }()
	return o.ref(ctx, r)
}

func (o *workOwners) addRefs(refs []store.WorkRef) {
	for _, ref := range refs {
		o.refs[threadKey{ref.Kind, ref.ID}] = &ref
	}
}
