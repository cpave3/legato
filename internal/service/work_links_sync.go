package service

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// WorkLinks keeps work_links right, by the rules of work_links.go. One
// process does: the one that serves the broker
// (cmd/legato/work_links_runtime.go).
type WorkLinks struct {
	db        *store.Store
	appLogins []string
	// Now is the clock; time.Now when nil.
	Now func() time.Time
	// After hears of each relink of Watch and each sweep of Watch and
	// SweepNow, once its links are written: the state engine, which works
	// out again what they concern. Nil for nobody.
	After func(context.Context, WorkLinked)

	mu sync.Mutex
}

// NewWorkLinks keeps the links of db. appLogins are the configured logins
// of Legato's own GitHub Apps (github.app_logins).
func NewWorkLinks(db *store.Store, appLogins []string) *WorkLinks {
	return &WorkLinks{db: db, appLogins: botLogins(appLogins)}
}

// WorkScope is what a relink is of: the threads of tasks, of runs and the
// runs around them, pull requests (WorkPRID), and the tasks of review tours.
type WorkScope struct {
	Tasks, Runs, PRs, Tours []string
}

// WorkLinked is what the events a relink was for concern: the cards of the
// threads they named, and those a thread left or came to, sorted; All for
// every card. PRs are the pull requests they named (WorkPRID), tied to a card
// or not. Causes are the events by name (workEventNames), or the sweep.
type WorkLinked struct {
	All    bool
	Cards  []string
	PRs    []string
	Causes []string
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
	links, err := o.linkAll(ctx)
	if err != nil {
		return 0, err
	}
	return w.apply(ctx, o, existing, links)
}

// linkAll reads every thread and works out its owner.
func (o *workOwners) linkAll(ctx context.Context) (map[threadKey]workOwner, error) {
	o.readAll(ctx)
	refs, err := o.db.ListWorkRefs(ctx)
	o.failed(err)
	o.addRefs(refs)
	o.allRefs = true
	prs, err := o.db.ListWorkPRs(ctx)
	o.failed(err)
	agents, err := o.db.ListWorkAgents(ctx)
	if o.failed(err) {
		return nil, o.err
	}
	links := map[threadKey]workOwner{}
	for id := range o.runs {
		links[threadKey{store.WorkLinkRun, id}] = o.run(ctx, id)
	}
	for id := range o.loops {
		links[threadKey{store.WorkLinkLoop, id}] = o.loopByID(ctx, id)
	}
	o.linkPRs(ctx, prs, links)
	for i := range agents {
		o.agents[agents[i].ExecutionID] = &agents[i]
		links[threadKey{store.WorkLinkAgent, agents[i].ExecutionID}] = o.agent(ctx, &agents[i])
	}
	for i := range refs {
		links[threadKey{refs[i].Kind, refs[i].ID}] = o.ref(ctx, &refs[i])
	}
	return links, o.err
}

func (o *workOwners) linkPRs(ctx context.Context, prs []store.WorkPR, links map[threadKey]workOwner) {
	for id, places := range workPRPlaces(prs) {
		links[threadKey{store.WorkLinkPR, id}] = o.pr(ctx, places)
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

// Relink links the threads of scope again, and says how many links it
// wrote: those linked to its tasks, and those that name a task, run, loop,
// pull request or agent of it. It reads the open Attention items, pending
// approvals, open operator items, live clones and live agents, which are
// few, to see which do, and of the rest only what is of the scope. What a
// change reaches by a longer way is the next sweep's.
func (w *WorkLinks) Relink(ctx context.Context, scope WorkScope) (int, error) {
	_, written, err := w.relink(ctx, scope)
	return written, err
}

func (w *WorkLinks) relink(ctx context.Context, scope WorkScope) (WorkLinked, int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, id := range scope.Tours {
		if tour, err := w.db.GetReviewTour(ctx, id); err == nil {
			scope.Tasks = append(scope.Tasks, tour.TaskID)
		}
	}
	r := &workRelink{db: w.db, o: newWorkOwners(w.db), in: threadSet{}, links: map[threadKey]workOwner{}}
	r.in.add(threadTask, scope.Tasks...)
	r.in.add(store.WorkLinkRun, scope.Runs...)
	r.in.add(store.WorkLinkPR, scope.PRs...)
	// Each step links threads that the steps after it may be named by.
	for _, step := range []func(context.Context) error{r.addLinked, r.linkRuns, r.linkLoops, r.linkPRs, r.linkAgents, r.linkRefs} {
		if err := step(ctx); err != nil {
			return WorkLinked{}, 0, err
		}
		if r.o.err != nil {
			return WorkLinked{}, 0, r.o.err
		}
	}
	existing, err := r.existing(ctx)
	if err != nil {
		return WorkLinked{}, 0, err
	}
	written, err := w.apply(ctx, r.o, existing, r.links)
	return WorkLinked{Cards: r.concerns(ctx, scope, existing), PRs: scope.PRs}, written, err
}

// threadSet is a set of threads and tasks.
type threadSet map[threadKey]bool

func (s threadSet) add(kind string, ids ...string) {
	for _, id := range ids {
		if id != "" {
			s[threadKey{kind, id}] = true
		}
	}
}

func (s threadSet) has(kind, id string) bool { return s[threadKey{kind, id}] }

// ids are the set's IDs of a kind, sorted.
func (s threadSet) ids(kind string) []string {
	var ids []string
	for key := range s {
		if key.Kind == kind {
			ids = append(ids, key.ID)
		}
	}
	slices.Sort(ids)
	return ids
}

// workRelink is one relink: in is its scope as it is found, a thread in it
// with no owner in links is gone.
type workRelink struct {
	db    *store.Store
	o     *workOwners
	in    threadSet
	links map[threadKey]workOwner
	// places are where its pull requests are named.
	places []store.WorkPR
}

func (r *workRelink) link(kind, id string, owner workOwner) {
	r.in.add(kind, id)
	r.links[threadKey{kind, id}] = owner
}

// addLinked takes in the parts of the scope's tasks, and what is linked to
// them.
func (r *workRelink) addLinked(ctx context.Context) error {
	parts, err := r.db.WorkPartIDs(ctx, r.in.ids(threadTask))
	if err != nil {
		return err
	}
	r.in.add(threadTask, parts...)
	linked, err := r.db.ListWorkLinksForTasks(ctx, r.in.ids(threadTask)...)
	for _, l := range linked {
		r.in.add(l.Kind, l.ThreadID)
	}
	return err
}

// linkRuns links the scope's runs, those that name its tasks, and the runs
// above and below them; their own tasks join the scope.
func (r *workRelink) linkRuns(ctx context.Context) error {
	naming, err := r.db.WorkRunIDsNaming(ctx, r.in.ids(threadTask))
	if err != nil {
		return err
	}
	r.in.add(store.WorkLinkRun, naming...)
	for _, run := range r.o.readRuns(ctx, r.in.ids(store.WorkLinkRun)) {
		r.link(store.WorkLinkRun, run.ID, r.o.run(ctx, run.ID))
		if row := r.o.taskRow(ctx, run.TaskID); row != nil && row.OwnRun != "" {
			r.in.add(threadTask, row.ID)
		}
	}
	return nil
}

func (r *workRelink) linkLoops(ctx context.Context) error {
	naming, err := r.db.WorkLoopIDsNaming(ctx, r.in.ids(threadTask), r.in.ids(store.WorkLinkRun))
	if err != nil {
		return err
	}
	r.in.add(store.WorkLinkLoop, naming...)
	loops, err := r.db.ListWorkLoopsByID(ctx, r.in.ids(store.WorkLinkLoop))
	r.o.addLoops(loops)
	for _, l := range loops {
		r.link(store.WorkLinkLoop, l.ID, r.o.loopByID(ctx, l.ID))
	}
	return err
}

func (r *workRelink) linkPRs(ctx context.Context) error {
	naming, err := r.db.WorkPRIDsNaming(ctx, r.in.ids(threadTask), r.in.ids(store.WorkLinkLoop))
	if err != nil {
		return err
	}
	r.in.add(store.WorkLinkPR, naming...)
	if r.places, err = r.db.ListWorkPRsByID(ctx, r.in.ids(store.WorkLinkPR)); err != nil {
		return err
	}
	r.o.linkPRs(ctx, r.places, r.links)
	return nil
}

// concerns are the cards a relink's scope concerns: those of the tasks, runs
// and pull requests it names, those of the loops of its runs and of their
// layers, and those a thread left or came to.
func (r *workRelink) concerns(ctx context.Context, scope WorkScope, existing []store.WorkLink) []string {
	var cards []string
	for _, id := range scope.Tasks {
		if card := r.o.task(ctx, id); card != "" {
			cards = append(cards, card)
		} else {
			cards = append(cards, id) // gone: so is its item
		}
	}
	for _, id := range scope.PRs {
		cards = append(cards, r.links[threadKey{store.WorkLinkPR, id}].Task)
	}
	for _, id := range scope.Runs {
		cards = append(cards, r.links[threadKey{store.WorkLinkRun, id}].Task)
		for _, loop := range r.o.loops {
			if loop != nil && loop.RunID == id {
				cards = append(cards, r.loopCards(loop.ID)...)
			}
		}
	}
	cards = append(cards, r.movedCards(existing)...)
	slices.Sort(cards)
	return slices.DeleteFunc(slices.Compact(cards), func(card string) bool { return card == "" })
}

// movedCards are the cards a thread left or came to.
func (r *workRelink) movedCards(existing []store.WorkLink) []string {
	var cards []string
	changed, gone := workLinkChanges(existing, r.links)
	moved := threadSet{}
	for _, link := range slices.Concat(changed, gone) {
		moved.add(link.Kind, link.ThreadID)
		cards = append(cards, link.TaskID)
	}
	for _, link := range existing {
		if moved.has(link.Kind, link.ThreadID) {
			cards = append(cards, link.TaskID)
		}
	}
	return cards
}

// loopCards are the card of a loop and those of its layers.
func (r *workRelink) loopCards(id string) []string {
	cards := []string{r.links[threadKey{store.WorkLinkLoop, id}].Task}
	for _, place := range r.places {
		if place.LoopID == id {
			cards = append(cards, r.links[threadKey{store.WorkLinkPR, WorkPRID(place.Repo, place.Number)}].Task)
		}
	}
	return cards
}

func (r *workRelink) linkAgents(ctx context.Context) error {
	agents, err := r.db.ListWorkAgents(ctx)
	for i := range agents {
		a := &agents[i]
		r.o.agents[a.ExecutionID] = a
		if r.in.has(store.WorkLinkAgent, a.ExecutionID) || r.in.has(threadTask, a.TaskID) ||
			r.in.has(threadTask, a.ExecutionTaskID) || r.in.has(store.WorkLinkRun, a.RunID) {
			r.link(store.WorkLinkAgent, a.ExecutionID, r.o.agent(ctx, a))
		}
	}
	return err
}

// linkRefs links the threads that name their work, the Attention items last:
// they may name any of the others.
func (r *workRelink) linkRefs(ctx context.Context) error {
	kept, err := r.db.ListWorkKeptRefsNaming(ctx, store.WorkRefNames{
		Tasks: r.in.ids(threadTask), Loops: r.in.ids(store.WorkLinkLoop), Runs: r.in.ids(store.WorkLinkRun),
		IDs: slices.Concat(r.in.ids(store.WorkLinkBrief), r.in.ids(store.WorkLinkPlan), r.in.ids(store.WorkLinkHandoff)),
	})
	if err != nil {
		return err
	}
	live, err := r.db.ListWorkLiveRefs(ctx)
	if err != nil {
		return err
	}
	refs := slices.Concat(kept, live)
	r.o.addRefs(refs)
	slices.SortStableFunc(refs, func(a, b store.WorkRef) int { return refRank(a) - refRank(b) })
	for i := range refs {
		if ref := &refs[i]; r.names(ref) {
			r.link(ref.Kind, ref.ID, r.o.ref(ctx, ref))
		}
	}
	return nil
}

func refRank(ref store.WorkRef) int {
	if ref.Kind == store.WorkLinkAttention {
		return 1
	}
	return 0
}

// names says a thread is of the scope, or names something that is.
func (r *workRelink) names(ref *store.WorkRef) bool {
	return slices.ContainsFunc([]threadKey{
		{ref.Kind, ref.ID}, {threadTask, ref.TaskID}, {threadTask, ref.OtherTaskID}, {store.WorkLinkLoop, ref.LoopID},
		{store.WorkLinkRun, ref.RunID}, {store.WorkLinkAgent, ref.ExecutionID}, sourceNames(ref),
	}, func(key threadKey) bool { return r.in[key] })
}

// existing are the links the scope's threads have.
func (r *workRelink) existing(ctx context.Context) ([]store.WorkLink, error) {
	threads := map[string][]string{}
	for key := range r.in {
		if key.Kind != threadTask {
			threads[key.Kind] = append(threads[key.Kind], key.ID)
		}
	}
	var links []store.WorkLink
	for kind, ids := range threads {
		found, err := r.db.ListWorkLinksOf(ctx, kind, ids)
		if err != nil {
			return nil, err
		}
		links = append(links, found...)
	}
	return links, nil
}

// apply writes what differs from the existing links, and drops those of
// threads links has no owner of. An eval's threads get no link: they are
// no card's work and tied to no card (dropEvalLinks).
func (w *WorkLinks) apply(ctx context.Context, o *workOwners, existing []store.WorkLink, links map[threadKey]workOwner) (int, error) {
	if err := dropEvalLinks(ctx, w.db, o, links); err != nil {
		return 0, err
	}
	changed, gone := workLinkChanges(existing, links)
	now := time.Now
	if w.Now != nil {
		now = w.Now
	}
	return len(changed) + len(gone), w.db.ApplyWorkLinks(ctx, changed, gone, now())
}

func workLinkChanges(existing []store.WorkLink, links map[threadKey]workOwner) (changed, gone []store.WorkLink) {
	todo := maps.Clone(links)
	for _, link := range existing {
		key := threadKey{link.Kind, link.ThreadID}
		owner, ok := todo[key]
		if !ok {
			gone = append(gone, link)
		} else if owner.Task == link.TaskID && owner.Via == link.Via {
			delete(todo, key)
		}
	}
	for key, owner := range todo {
		changed = append(changed, store.WorkLink{Kind: key.Kind, ThreadID: key.ID, TaskID: owner.Task, Via: owner.Via})
	}
	return changed, gone
}

// UntiedThread is a live thread tied to no work.
type UntiedThread struct {
	Kind     string `json:"kind"`
	ThreadID string `json:"thread_id"`
	Title    string `json:"title,omitempty"`
	// Since is when it began, "" for a pull request.
	Since string `json:"since,omitempty"`
	// Archived says it is tied to an archived card: no other can be chosen.
	Archived bool `json:"archived,omitempty"`
}

// Untied lists the live threads tied to no work: open runs, open review
// loops, running agents, those of an archived card too (not the Reeve's, nor an ephemeral task's) and open
// pull requests Legato's author App opened.
func (w *WorkLinks) Untied(ctx context.Context) ([]UntiedThread, error) {
	threads, err := w.db.ListUntiedWork(ctx, endedRunStatuses)
	if err != nil {
		return nil, err
	}
	// An eval's threads have no link, so none is listed; one linked before
	// its task was marked waits for the next sweep, unlisted (IsEval).
	marks, err := ReadEvalMarks(ctx, w.db)
	if err != nil {
		return nil, err
	}
	out := []UntiedThread{}
	for _, t := range threads {
		if marks.IsEvalUntied(t.Kind, t.ThreadID, "") {
			continue
		}
		out = append(out, UntiedThread{Kind: t.Kind, ThreadID: t.ThreadID, Title: t.Title, Since: t.Since, Archived: t.Archived})
	}
	places, err := w.db.ListUntiedWorkPRs(ctx)
	if err != nil {
		return nil, err
	}
	logins := (&ReviewAuthors{db: w.db, appLogins: w.appLogins}).logins(ctx)
	prs := workPRPlaces(places)
	for _, id := range slices.Sorted(maps.Keys(prs)) {
		if untiedPR(prs[id], logins) {
			out = append(out, UntiedThread{Kind: store.WorkLinkPR, ThreadID: id, Title: workPRTitle(prs[id])})
		}
	}
	return out, nil
}

// untiedPR says a pull request is open and Legato's author App opened it.
func untiedPR(places []store.WorkPR, logins []string) bool {
	ours := false
	for _, place := range places {
		ours = ours || anyLogin(logins, place.Author)
	}
	return ours && workPRState(places) == "open"
}

// workPRState is a pull request's state, the cache's word first.
func workPRState(places []store.WorkPR) string {
	return workPRWord(places, func(place store.WorkPR) string { return place.State })
}

func workPRTitle(places []store.WorkPR) string {
	return workPRWord(places, func(place store.WorkPR) string { return place.Title })
}

// workPRWord is what the first of the places that says something says, or
// the cache when it does.
func workPRWord(places []store.WorkPR, said func(store.WorkPR) string) string {
	word := ""
	for _, place := range places {
		if found := said(place); found != "" && (word == "" || place.Cached) {
			word = found
		}
	}
	return word
}

// dropEvalLinks leaves out of links the threads of evals (IsEval): an eval
// run and the runs it called, an agent on an eval run's task, and what names
// one of those, whatever card the rules would tie them to (a shadow's agent
// is attributed to the primary's card). A thread whose card is an eval task
// is left out too.
func dropEvalLinks(ctx context.Context, db *store.Store, o *workOwners, links map[threadKey]workOwner) error {
	marks, err := ReadEvalMarks(ctx, db)
	if err != nil {
		return err
	}
	agent := func(executionID string) bool {
		a := o.agents[executionID]
		// A marked execution is an eval's wherever it runs: a shadow
		// reviewer runs on the real loop's card (LEG-1092).
		return marks.IsEvalExecution(executionID) || a != nil && (marks.IsEval(a.ExecutionTaskID) || marks.IsEvalRun(a.RunID))
	}
	for key, owner := range links {
		eval := marks.IsEval(owner.Task) || marks.IsEval(owner.Named)
		switch key.Kind {
		case store.WorkLinkRun:
			eval = eval || marks.IsEvalRun(key.ID)
		case store.WorkLinkAgent:
			eval = eval || agent(key.ID)
		}
		if ref := o.refs[key]; ref != nil {
			eval = eval || marks.IsEval(ref.TaskID) || marks.IsEvalRun(ref.RunID) || agent(ref.ExecutionID)
		}
		if eval {
			delete(links, key)
		}
	}
	return nil
}
