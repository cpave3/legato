package service

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// Links (LEG-737): which one work item each thread of work belongs to. The
// work item is a card (tasks.id); a thread is a run, a review loop, a pull
// request, an agent, a brief, an Attention item, an approval, an operator
// item, a handoff, a clone or a plan. This file is the one owner order, and
// the one that reads a source's key to say whose work something is. A few
// readers still pick among a loop's tasks themselves and have yet to ask
// it: reviewUsage (token_usage_spans.go), briefCard (review_brief_step.go),
// briefAskTarget (review_brief_queue.go) and cardStewards (board.go).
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
	refs     map[[2]string]*store.WorkRef
	repos    map[string][]store.Task
	runOwner map[string]*workOwner // nil while it is worked out
	// all says every task, run and loop has been read.
	all bool
}

func newWorkOwners(db *store.Store) *workOwners {
	return &workOwners{db: db, tasks: map[string]*store.WorkTask{}, runs: map[string]*store.WorkRun{},
		cards: map[string][]string{}, loops: map[string]*store.WorkLoop{}, agents: map[string]*store.WorkAgent{},
		repos: map[string][]store.Task{}, runOwner: map[string]*workOwner{}}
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

func (o *workOwners) addRuns(runs []store.WorkRun) {
	for i := range runs {
		if _, known := o.runs[runs[i].ID]; !known {
			o.runs[runs[i].ID] = &runs[i]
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
	for i := range loops {
		o.loops[loops[i].ID] = &loops[i]
	}
}

// readRuns reads the trees of the given runs: every run above and below.
func (o *workOwners) readRuns(ctx context.Context, ids []string) []store.WorkRun {
	runs, err := o.db.ListWorkRunTrees(ctx, ids)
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
	row := o.taskRow(ctx, id)
	switch {
	case row == nil || row.Kind == store.TaskKindReeve:
		return ""
	case row.Parent != "":
		return o.task(ctx, row.Parent)
	case row.OwnRun != "":
		return o.run(ctx, row.OwnRun).Task
	}
	return row.ID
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
	run := o.runRow(ctx, id)
	for depth := 0; run != nil && depth < workRunDepth; depth++ {
		if owner := o.runNames(ctx, run); owner.Task != "" {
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
	for _, rule := range [][2]string{{WorkViaAuthorTask, author}, {WorkViaLinkedTask, linked}, {WorkViaHostTask, host}} {
		if owner := o.named(ctx, rule[0], rule[1]); owner.Task != "" {
			return owner
		}
	}
	return workOwner{}
}

// reviewLoop is the owner of a loop record.
func (o *workOwners) reviewLoop(ctx context.Context, l *store.ReviewLoop) workOwner {
	return o.loop(ctx, l.AuthorTask, l.LinkedTask, l.HostTask)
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
	return o.loop(ctx, l.AuthorTask, l.LinkedTask, l.HostTask)
}

// pr is a pull request's owner, from every place that names it: its layer's
// author in an open loop, else the card that tracks its branch, else owner
// lookup, else its open loop's owner. A closed loop ties nothing to itself.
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

// prLoop is its open loop's owner.
func (o *workOwners) prLoop(ctx context.Context, places []store.WorkPR) workOwner {
	for _, place := range openLoopPlaces(places) {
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
	return workOwner{}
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
// names. This is the one place a source's key is read.
func (o *workOwners) source(ctx context.Context, r *store.WorkRef) workOwner {
	part := func(sep string, n int) string {
		parts := strings.Split(r.SourceKey, sep)
		if n >= len(parts) {
			return ""
		}
		return parts[n]
	}
	if r.Kind == store.WorkLinkApproval {
		switch r.Source {
		case ApprovalSourceAgentPermission, ApprovalSourceAgentQuestion, ApprovalSourceCredential:
			return o.agentByID(ctx, part("/", 0))
		}
		return workOwner{}
	}
	if r.Kind != store.WorkLinkAttention {
		return workOwner{}
	}
	switch r.Source {
	case "workflows":
		return o.run(ctx, part(":", 0))
	case "agents":
		return o.agentByID(ctx, r.SourceKey)
	case "engram", CredentialSocketAttentionProducer, ManagedHookAttentionProducer:
		return o.agentByID(ctx, part(":", 1))
	case prAttentionProducer, ReviewPromptAttentionProducer:
		return o.named(ctx, WorkViaTask, part(":", 0))
	case "approvals":
		return o.refByID(ctx, store.WorkLinkApproval, r.SourceKey)
	case "plans":
		return o.refByID(ctx, store.WorkLinkPlan, r.SourceKey)
	case OperatorItemsAttentionProducer:
		return o.refByID(ctx, store.WorkLinkOperatorItem, r.SourceKey)
	case HandoffAttentionProducer:
		return o.refByID(ctx, store.WorkLinkHandoff, r.SourceKey)
	}
	return workOwner{}
}

func (o *workOwners) refByID(ctx context.Context, kind, id string) workOwner {
	if o.refs == nil {
		o.readRefs(ctx)
	}
	if r := o.refs[[2]string{kind, id}]; r != nil {
		return o.ref(ctx, r)
	}
	return workOwner{}
}

func (o *workOwners) readRefs(ctx context.Context) []store.WorkRef {
	refs, err := o.db.ListWorkRefs(ctx)
	o.refs = map[[2]string]*store.WorkRef{}
	if o.failed(err) {
		return nil
	}
	for i := range refs {
		o.refs[[2]string{refs[i].Kind, refs[i].ID}] = &refs[i]
	}
	return refs
}

// linkedPRTask is the board task a pull request belongs to, or "": a task
// that tracks it on one of its branches first (a stack's middle pull request
// too), else owner lookup. branch may be what GitHub says it is of.
func linkedPRTask(ctx context.Context, db *store.Store, owners ReviewRunOwners, repo string, number int, branch string) string {
	if tracked := trackedPRTask(ctx, db, repo, number); tracked != "" || owners == nil {
		return tracked
	}
	matches, err := owners.Lookup(ctx, OwnerQuery{Repo: repo, PR: number, Branch: branch})
	if err != nil || len(matches) == 0 {
		return ""
	}
	return matches[0].Task.ID
}

// trackedPRTask is the board task that tracks a pull request on one of its
// branches (the first, by ID), or "".
func trackedPRTask(ctx context.Context, db *store.Store, repo string, number int) string {
	places, err := db.ListWorkPRsByID(ctx, []string{WorkPRID(repo, number)})
	if err != nil {
		return ""
	}
	if ids := trackedBy(places); len(ids) > 0 {
		return ids[0]
	}
	return ""
}

// taskRuns lists a task's runs, newest first: those that are its work, those
// that name it or whose steps worked on it, and every run above them.
func taskRuns(ctx context.Context, db *store.Store, taskID string) ([]store.WorkflowRun, error) {
	o := newWorkOwners(db)
	naming, err := db.WorkRunIDsNaming(ctx, []string{taskID})
	if err != nil {
		return nil, err
	}
	links, err := db.ListWorkLinksForTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	seeds := slices.Clone(naming)
	for _, link := range links {
		if link.Kind == store.WorkLinkRun {
			seeds = append(seeds, link.ThreadID)
		}
	}
	listed := map[string]bool{}
	list := func(id string) {
		for run := o.runs[id]; run != nil && !listed[run.ID]; run = o.runs[run.ParentRunID] {
			listed[run.ID] = true
		}
	}
	tree := o.readRuns(ctx, seeds)
	for _, id := range naming {
		list(id)
	}
	for _, run := range tree {
		if o.run(ctx, run.ID).Task == taskID {
			list(run.ID)
		}
	}
	if o.err != nil {
		return nil, o.err
	}
	ids := make([]string, 0, len(listed))
	for id := range listed {
		ids = append(ids, id)
	}
	return db.ListWorkflowRunsByID(ctx, ids)
}

// openReviewLoop is an open review loop, whose work it is, and the step that
// waits on it ("" when none does).
type openReviewLoop struct {
	store.ReviewLoop
	Owner workOwner
	Path  string
}

// handoff says a handed-off card hosts the loop: its author is the card's
// own agent.
func (l openReviewLoop) handoff() bool {
	return l.HandoffID != "" || l.OwnerKind == store.ReviewLoopOwnerHandoff
}

// author is the task whose agent the loop's reviewer answers to, "" for a
// loop no card owns.
func (l openReviewLoop) author() string {
	switch {
	case l.handoff():
		return l.HostTask
	case l.Owner.Via != WorkViaHostTask:
		return l.Owner.Named
	case l.Owner.Task != l.HostTask:
		return l.Owner.Task // the card of the run that hosts it
	}
	return ""
}

// openReviewLoops are the review loops agents are related through, by host
// task: a handoff's while its handoff is open, and a run's while one of its
// steps waits on it (reviewWaitingSteps).
func openReviewLoops(ctx context.Context, db *store.Store) ([]openReviewLoop, error) {
	loops, err := db.ListOpenReviewLoops(ctx)
	if err != nil {
		return nil, err
	}
	waiting, err := reviewLoopSteps(ctx, db)
	if err != nil {
		return nil, err
	}
	o := newWorkOwners(db)
	var out []openReviewLoop
	for _, rec := range loops {
		if rec.Phase == ReviewPhaseEnded || rec.Phase == ReviewPhaseSkipped {
			continue
		}
		path, waits := waiting[rec.RunID]
		l := openReviewLoop{ReviewLoop: rec, Owner: o.reviewLoop(ctx, &rec), Path: path}
		if l.handoff() {
			if waits, err = handoffOpen(ctx, db, l.HostTask); err != nil {
				return nil, err
			}
		}
		if waits {
			out = append(out, l)
		}
	}
	slices.SortFunc(out, func(a, b openReviewLoop) int { return strings.Compare(a.HostTask, b.HostTask) })
	return out, o.err
}

// reviewLoopSteps is the step each run waits on its review loop in: the one
// the run is at, the newest it started.
func reviewLoopSteps(ctx context.Context, db *store.Store) (map[string]string, error) {
	attempts, err := db.ListWaitingWorkflowAttemptsByExecutors(ctx, slices.Sorted(maps.Keys(reviewWaitingSteps)))
	if err != nil {
		return nil, err
	}
	waiting := map[string]string{}
	for _, attempt := range attempts { // oldest first
		waiting[attempt.RunID] = attempt.Path
	}
	return waiting, nil
}

// handoffOpen says a card's handoff is open.
func handoffOpen(ctx context.Context, db *store.Store, card string) (bool, error) {
	_, err := db.OpenHandoffForTask(ctx, card)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// WorkLinks keeps work_links right. One process does: the one that serves
// the broker (cmd/legato/work_links_runtime.go).
type WorkLinks struct {
	db        *store.Store
	appLogins []string
	// Now is the clock; time.Now when nil.
	Now func() time.Time

	mu sync.Mutex
}

// NewWorkLinks keeps the links of db. appLogins are the configured logins
// of Legato's own GitHub Apps (github.app_logins).
func NewWorkLinks(db *store.Store, appLogins []string) *WorkLinks {
	return &WorkLinks{db: db, appLogins: botLogins(appLogins)}
}

// WorkScope is what a relink is of: the threads of tasks, of runs and the
// runs around them, and pull requests (WorkPRID).
type WorkScope struct {
	Tasks, Runs, PRs []string
}

// Sweep links every thread, and says how many links it wrote: none when
// nothing changed.
func (w *WorkLinks) Sweep(ctx context.Context) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	existing, err := w.db.ListWorkLinks(ctx)
	if err != nil {
		return 0, err
	}
	o := newWorkOwners(w.db)
	o.readAll(ctx)
	prs, err := w.db.ListWorkPRs(ctx)
	if err != nil {
		return 0, err
	}
	links := map[[2]string]workOwner{}
	for id := range o.runs {
		links[[2]string{store.WorkLinkRun, id}] = o.run(ctx, id)
	}
	for id := range o.loops {
		links[[2]string{store.WorkLinkLoop, id}] = o.loopByID(ctx, id)
	}
	w.linkRest(ctx, o, prs, links)
	if o.err != nil {
		return 0, o.err
	}
	return w.apply(ctx, existing, links, func(store.WorkLink) bool { return true })
}

// Relink links the threads of scope again, and says how many links it
// wrote. The few threads that name their work themselves (agents, open
// Attention items, approvals and the like) are all linked each time.
func (w *WorkLinks) Relink(ctx context.Context, scope WorkScope) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	existing, err := w.db.ListWorkLinks(ctx)
	if err != nil {
		return 0, err
	}
	tasks := slices.Clone(scope.Tasks)
	for _, id := range scope.Tasks {
		parts, err := w.db.WorkPartIDs(ctx, id)
		if err != nil {
			return 0, err
		}
		tasks = append(tasks, parts...)
	}
	runs, prs := slices.Clone(scope.Runs), slices.Clone(scope.PRs)
	var loops []string
	for _, link := range existing {
		if link.TaskID == "" || !slices.Contains(tasks, link.TaskID) {
			continue
		}
		switch link.Kind {
		case store.WorkLinkRun:
			runs = append(runs, link.ThreadID)
		case store.WorkLinkLoop:
			loops = append(loops, link.ThreadID)
		case store.WorkLinkPR:
			prs = append(prs, link.ThreadID)
		}
	}
	naming, err := w.db.WorkRunIDsNaming(ctx, tasks)
	if err != nil {
		return 0, err
	}
	o := newWorkOwners(w.db)
	links := map[[2]string]workOwner{}
	seen := map[[2]string]bool{}
	asked := func(kind string, ids ...string) {
		for _, id := range ids {
			seen[[2]string{kind, id}] = true
		}
	}
	runs = append(runs, naming...)
	asked(store.WorkLinkRun, runs...)
	for _, run := range o.readRuns(ctx, runs) {
		links[[2]string{store.WorkLinkRun, run.ID}] = o.run(ctx, run.ID)
		runs = append(runs, run.ID)
		if row := o.taskRow(ctx, run.TaskID); row != nil && row.OwnRun != "" {
			tasks = append(tasks, row.ID)
		}
	}
	namingLoops, err := w.db.WorkLoopIDsNaming(ctx, tasks, runs)
	if err != nil {
		return 0, err
	}
	loops = append(loops, namingLoops...)
	asked(store.WorkLinkLoop, loops...)
	rows, err := w.db.ListWorkLoopsByID(ctx, loops)
	if err != nil {
		return 0, err
	}
	o.addLoops(rows)
	for _, l := range rows {
		links[[2]string{store.WorkLinkLoop, l.ID}] = o.loopByID(ctx, l.ID)
	}
	namingPRs, err := w.db.WorkPRIDsNaming(ctx, tasks, loops)
	if err != nil {
		return 0, err
	}
	prs = append(prs, namingPRs...)
	asked(store.WorkLinkPR, prs...)
	places, err := w.db.ListWorkPRsByID(ctx, prs)
	if err != nil {
		return 0, err
	}
	w.linkRest(ctx, o, places, links)
	if o.err != nil {
		return 0, o.err
	}
	return w.apply(ctx, existing, links, func(l store.WorkLink) bool {
		switch l.Kind {
		case store.WorkLinkRun, store.WorkLinkLoop, store.WorkLinkPR:
			return seen[[2]string{l.Kind, l.ThreadID}]
		}
		return true
	})
}

// linkRest links the pull requests and every thread that names its work
// itself.
func (w *WorkLinks) linkRest(ctx context.Context, o *workOwners, prs []store.WorkPR, links map[[2]string]workOwner) {
	for id, places := range workPRPlaces(prs) {
		links[[2]string{store.WorkLinkPR, id}] = o.pr(ctx, places)
	}
	agents, err := w.db.ListWorkAgents(ctx)
	if o.failed(err) {
		return
	}
	for i := range agents {
		o.agents[agents[i].ExecutionID] = &agents[i]
		links[[2]string{store.WorkLinkAgent, agents[i].ExecutionID}] = o.agent(ctx, &agents[i])
	}
	refs := o.readRefs(ctx)
	for i := range refs {
		links[[2]string{refs[i].Kind, refs[i].ID}] = o.ref(ctx, &refs[i])
	}
}

func workPRPlaces(prs []store.WorkPR) map[string][]store.WorkPR {
	out := map[string][]store.WorkPR{}
	for _, pr := range prs {
		id := WorkPRID(pr.Repo, pr.Number)
		out[id] = append(out[id], pr)
	}
	return out
}

// apply writes what differs from the existing links, and drops those of
// threads that are gone among the ones covered says were asked about.
func (w *WorkLinks) apply(ctx context.Context, existing []store.WorkLink, links map[[2]string]workOwner, covered func(store.WorkLink) bool) (int, error) {
	var changed, gone []store.WorkLink
	had := map[[2]string]bool{}
	for _, link := range existing {
		key := [2]string{link.Kind, link.ThreadID}
		had[key] = true
		owner, ok := links[key]
		switch {
		case !ok && covered(link):
			gone = append(gone, link)
		case ok && (owner.Task != link.TaskID || owner.Via != link.Via):
			changed = append(changed, store.WorkLink{Kind: link.Kind, ThreadID: link.ThreadID, TaskID: owner.Task, Via: owner.Via})
		}
	}
	for key, owner := range links {
		if !had[key] {
			changed = append(changed, store.WorkLink{Kind: key[0], ThreadID: key[1], TaskID: owner.Task, Via: owner.Via})
		}
	}
	now := time.Now
	if w.Now != nil {
		now = w.Now
	}
	return len(changed) + len(gone), w.db.ApplyWorkLinks(ctx, changed, gone, now())
}

// UntiedThread is a live thread tied to no work.
type UntiedThread struct {
	Kind     string `json:"kind"`
	ThreadID string `json:"thread_id"`
	Title    string `json:"title,omitempty"`
	// Since is when it began, "" for a pull request.
	Since string `json:"since,omitempty"`
}

// Untied lists the live threads tied to no work: open runs, open review
// loops, running agents (not the Reeve's, nor an ephemeral task's) and open
// pull requests Legato's author App opened.
func (w *WorkLinks) Untied(ctx context.Context) ([]UntiedThread, error) {
	links, err := w.db.ListUntiedWorkLinks(ctx, store.WorkLinkRun, store.WorkLinkLoop, store.WorkLinkPR, store.WorkLinkAgent)
	if err != nil {
		return nil, err
	}
	ids := map[string][]string{}
	for _, link := range links {
		ids[link.Kind] = append(ids[link.Kind], link.ThreadID)
	}
	out := []UntiedThread{}
	runs, err := w.db.ListWorkRunTrees(ctx, ids[store.WorkLinkRun])
	if err != nil {
		return nil, err
	}
	for _, run := range runs {
		if runLive(run.Status) && slices.Contains(ids[store.WorkLinkRun], run.ID) {
			out = append(out, UntiedThread{Kind: store.WorkLinkRun, ThreadID: run.ID, Title: run.Title, Since: run.CreatedAt})
		}
	}
	loops, err := w.db.ListWorkLoopsByID(ctx, ids[store.WorkLinkLoop])
	if err != nil {
		return nil, err
	}
	for _, l := range loops {
		if l.State == store.ReviewLoopOpenState {
			out = append(out, UntiedThread{Kind: store.WorkLinkLoop, ThreadID: l.ID, Title: l.Repo, Since: l.CreatedAt})
		}
	}
	places, err := w.db.ListWorkPRsByID(ctx, ids[store.WorkLinkPR])
	if err != nil {
		return nil, err
	}
	logins := (&ReviewAuthors{db: w.db, appLogins: w.appLogins}).logins(ctx)
	named := workPRPlaces(places)
	for _, id := range ids[store.WorkLinkPR] {
		if untiedPR(named[id], logins) {
			out = append(out, UntiedThread{Kind: store.WorkLinkPR, ThreadID: id, Title: workPRTitle(named[id])})
		}
	}
	o := newWorkOwners(w.db)
	for _, id := range ids[store.WorkLinkAgent] {
		agent, err := w.db.GetWorkAgent(ctx, id)
		if err != nil {
			return nil, err
		}
		if agent == nil || agent.Status != store.ExecutionRunning {
			continue
		}
		if row := o.taskRow(ctx, agent.ExecutionTaskID); row != nil && (row.Ephemeral || row.Kind == store.TaskKindReeve) {
			continue
		}
		out = append(out, UntiedThread{Kind: store.WorkLinkAgent, ThreadID: id, Title: agent.Title, Since: agent.StartedAt})
	}
	return out, o.err
}

// untiedPR says a pull request is open and Legato's author App opened it.
func untiedPR(places []store.WorkPR, logins []string) bool {
	state, ours := "", false
	for _, place := range places {
		if place.State != "" && (state == "" || place.Cached) {
			state = place.State
		}
		ours = ours || anyLogin(logins, place.Author)
	}
	return ours && state == "open"
}

func workPRTitle(places []store.WorkPR) string {
	title := ""
	for _, place := range places {
		if place.Title != "" && (title == "" || place.Cached) {
			title = place.Title
		}
	}
	return title
}
