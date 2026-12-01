package service

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// Conditions are read after the facts (LEG-740): what each item waits for, by
// its ticket's open blockers, the pull requests its own are stacked on, the
// card whose review loop holds them, a review someone else owes, the waits
// Legato records, and what was declared; then what is known of each target.
// The predicates (work_predicates.go) answer from that.

// workConditionReader reads the conditions of some cards at once.
type workConditionReader struct {
	db   *store.Store
	opts WorkEngineOptions
	now  time.Time

	facts  map[string]*WorkFacts
	before map[string]store.WorkItemRow
	// ids are the cards that have conditions of their own: those not away.
	ids []string

	// states are the items decided is asked of, and cards, prs and owners
	// what else is known of targets: cards, and pull requests and the cards
	// they are linked to by WorkPRID.
	states map[string]WorkTargetFact
	cards  workCards
	prs    map[string]store.PRStatusRow
	owners map[string]string
	// merges are the pull requests of the cards running is asked of.
	merges map[string][]string
	// tickets are when each provider's tickets were read.
	tickets map[string]time.Time
}

// readWorkConditions gives each card's facts its conditions, with the answer
// each had in the card's row, and gives the declared ones that are met.
func readWorkConditions(ctx context.Context, db *store.Store, opts WorkEngineOptions, now time.Time, facts map[string]*WorkFacts, before map[string]store.WorkItemRow) (met []int64, err error) {
	r := &workConditionReader{db: db, opts: opts, now: now, facts: facts, before: before, states: map[string]WorkTargetFact{}, tickets: map[string]time.Time{}}
	for _, id := range slices.Sorted(maps.Keys(facts)) {
		if facts[id].Away == nil {
			r.ids = append(r.ids, id)
		}
	}
	for _, step := range []func(context.Context) error{
		r.readOperator, r.fromTickets, r.fromStacks, r.fromLoops, r.fromReviews, r.fromMerges, r.fromWaits, r.fromDeclared,
		r.readPRTargets, r.readCardTargets, r.readMerges, r.readStates, r.readTicketTimes, r.know, r.readFrees,
	} {
		if err := step(ctx); err != nil {
			return nil, err
		}
	}
	for _, id := range r.ids {
		met = append(met, r.settle(facts[id])...)
	}
	return met, r.findCycles(ctx)
}

// each is every condition gathered, with its card.
func (r *workConditionReader) each(predicate string, do func(f *WorkFacts, c *WorkConditionFact)) {
	for _, id := range r.ids {
		f := r.facts[id]
		for i := range f.Conditions {
			if c := &f.Conditions[i]; predicate == "" || c.Predicate == predicate {
				do(f, c)
			}
		}
	}
}

func (f *WorkFacts) waitFor(predicate, target, source, reason string) *WorkConditionFact {
	f.Conditions = append(f.Conditions, WorkConditionFact{Predicate: predicate, Target: target, Source: source, Reason: reason})
	return &f.Conditions[len(f.Conditions)-1]
}

// fromTickets adds the open blockers of the cards' tickets.
func (r *workConditionReader) fromTickets(context.Context) error {
	for _, id := range r.ids {
		if f := r.facts[id]; f.Ticket != nil {
			for _, key := range f.Ticket.BlockedBy {
				f.waitFor(WorkPredicateClosed, strings.ToUpper(key), WorkFromTicket, "")
			}
		}
	}
	return nil
}

// fromStacks adds the open pull requests that the cards' own are stacked on,
// where those are another card's, or no card's.
func (r *workConditionReader) fromStacks(ctx context.Context) error {
	if err := r.fillBases(ctx); err != nil {
		return err
	}
	bases, err := r.stackBases(ctx)
	if err != nil {
		return err
	}
	r.eachOpen(func(f *WorkFacts, pr *WorkPRFact) {
		if base, stacked := bases[pr.baseKey()]; stacked && !f.has(base) {
			f.waitFor(WorkPredicateMerged, base, WorkFromStack, pr.name()+" is stacked on it").On = pr.id()
		}
	})
	return nil
}

// eachOpen is every open pull request of the cards.
func (r *workConditionReader) eachOpen(do func(f *WorkFacts, pr *WorkPRFact)) {
	for _, id := range r.ids {
		for _, pr := range r.facts[id].openPRs() {
			do(r.facts[id], pr)
		}
	}
}

// baseKey is the branch a pull request merges into.
func (pr *WorkPRFact) baseKey() string {
	return store.PRBranchKey(strings.ToLower(pr.Repo), pr.BaseBranch)
}

// stackBases are the open pull requests (WorkPRID) of the branches the cards'
// merge into. A fork's main into main is the base of nothing here.
func (r *workConditionReader) stackBases(ctx context.Context) (map[string]string, error) {
	var keys []string
	r.eachOpen(func(_ *WorkFacts, pr *WorkPRFact) { keys = append(keys, pr.baseKey()) })
	rows, err := r.db.ListOpenPRsOfBranches(ctx, keys)
	bases := map[string]string{}
	for _, row := range rows {
		if status, ok := keptStatus(row); ok && status.BaseBranch != row.Branch {
			bases[store.PRBranchKey(row.Repo, row.Branch)] = WorkPRID(row.Repo, row.Number)
		}
	}
	return bases, err
}

// has says a pull request is the item's.
func (f *WorkFacts) has(pr string) bool {
	return slices.ContainsFunc(f.PRs, func(own WorkPRFact) bool { return own.id() == pr })
}

// fillBases gives the open pull requests whose base GitHub has not said the
// one recorded with their branch, else the one in the recorded stack of
// their card's clone.
func (r *workConditionReader) fillBases(ctx context.Context) error {
	without := map[string][]*WorkPRFact{}
	r.eachOpen(func(f *WorkFacts, pr *WorkPRFact) {
		if pr.BaseBranch == "" {
			without[f.TaskID] = append(without[f.TaskID], pr)
		}
	})
	ids := slices.Sorted(maps.Keys(without))
	branches, err := r.db.ListWorkBranches(ctx, ids)
	if err != nil {
		return err
	}
	for _, branch := range branches {
		fillFromBranch(branch, without[branch.TaskID])
	}
	stacks, err := r.db.ListWorkCloneStacks(ctx, ids)
	for _, stack := range stacks {
		fillFromStack(stack, without[stack.TaskID])
	}
	return err
}

// fillFromBranch gives the pull request of a tracked branch its base.
func fillFromBranch(branch store.WorkBranchRow, prs []*WorkPRFact) {
	for _, pr := range prs {
		if pr.Number == branch.Number && strings.EqualFold(pr.Repo, branch.Repo) {
			pr.HeadBranch, pr.BaseBranch = cmp.Or(pr.HeadBranch, branch.Branch), branch.Base
		}
	}
}

// fillFromStack gives the pull requests without a base their parent in a
// recorded stack; one that cannot be read gives none.
func fillFromStack(stack store.WorkCloneStack, prs []*WorkPRFact) {
	var branches []TaskStackBranch
	if json.Unmarshal([]byte(stack.Branches), &branches) != nil {
		return
	}
	for _, b := range branches {
		for _, pr := range prs {
			if pr.BaseBranch == "" && pr.HeadBranch == b.Name && strings.EqualFold(pr.Repo, stack.Repo) {
				pr.BaseBranch = b.Parent
			}
		}
	}
}

// fromLoops adds the cards whose open review loops hold the cards' pull
// requests: a decision one waits for is waited for by all.
func (r *workConditionReader) fromLoops(context.Context) error {
	for _, id := range r.ids {
		f := r.facts[id]
		for i := range f.Loops {
			loop := &f.Loops[i]
			if !loop.Open || loop.Owner == "" || loop.Owner == id {
				continue
			}
			held := slices.DeleteFunc(f.openPRs(), func(pr *WorkPRFact) bool { return loop.layer(pr) == nil })
			if len(held) > 0 {
				f.waitFor(WorkPredicateDecided, loop.Owner, WorkFromLoop, sharedWords(held))
			}
		}
	}
	return nil
}

func sharedWords(prs []*WorkPRFact) string {
	if len(prs) > 3 {
		return fmt.Sprintf("%s, %s and %d more share its review loop", prs[0].name(), prs[1].name(), len(prs)-2)
	}
	return prsDo(prs, "shares its review loop", "share its review loop")
}

// fromReviews adds the required reviews that are all a merge waits for where
// the operator has given theirs at this head, or opened the pull request and
// so cannot. Who the operator is on GitHub may not be known: then none.
func (r *workConditionReader) fromReviews(context.Context) error {
	for _, id := range r.ids {
		operator := r.facts[id].Operator
		if operator == "" {
			continue
		}
		owed := r.reviewsOwed(id)
		for _, pr := range r.facts[id].openPRs() {
			if reason := pr.operatorDone(operator); reason != "" {
				r.addReview(r.facts[id], pr, reason, owed[pr.id()])
			}
		}
	}
	return nil
}

// addReview adds the review a pull request the operator is done with waits
// for, or waited for (owed) when it was last read.
func (r *workConditionReader) addReview(f *WorkFacts, pr *WorkPRFact, reason string, owed bool) {
	if (pr.onlyReviewLeft() && f.loopAllows(pr)) || (pr.unread() && owed) {
		c := f.waitFor(WorkPredicateReviewedBy, pr.id(), WorkFromReview, reason)
		c.On, c.Known = pr.id(), WorkTargetFact{State: pr.Verdict.State, Behind: r.opts.Budgets.source(WorkSourceGitHub, "", pr.ReadAt, r.now).Behind}
	}
}

// reviewsOwed are the pull requests of a card whose review someone else owed
// when it was last worked out.
func (r *workConditionReader) reviewsOwed(taskID string) map[string]bool {
	owed := map[string]bool{}
	for _, c := range workOfRow(r.before[taskID]).Conditions {
		owed[c.On] = owed[c.On] || (c.Predicate == WorkPredicateReviewedBy && c.Answer == WorkUnmet)
	}
	return owed
}

// unread says what a pull request's merge waits for is not known now: it was
// pushed to, or GitHub works it out.
func (pr *WorkPRFact) unread() bool {
	return pr.Verdict.State == PRUnread || pr.Verdict.State == PRUnknown
}

// operatorDone says why the operator cannot give the review a pull request
// waits for, "" when they can.
func (pr *WorkPRFact) operatorDone(operator string) string {
	switch {
	case strings.EqualFold(pr.Author, operator):
		return "you opened " + pr.name()
	case slices.ContainsFunc(pr.ApprovedBy, func(login string) bool { return strings.EqualFold(login, operator) }):
		return "you approved " + pr.name()
	}
	return ""
}

// workWaitLabels are the waits an item cannot end by itself: a reviewer's
// slot and an author away are its review's, an answer of the Reeve and a
// service a step waits on come without anything of the item.
var workWaitLabels = map[string]string{
	WorkWaitSwarmSlot: "a free swarm agent", WorkWaitSwarmStep: "its swarm's earlier step",
	WorkWaitHandoffStart: "its agent to start", WorkWaitHookGate: "its agent's managed hooks",
}

// fromWaits adds those waits, the threads of one kind as one.
func (r *workConditionReader) fromWaits(context.Context) error {
	for _, id := range r.ids {
		f := r.facts[id]
		details := map[string][]string{}
		for _, wait := range f.Waits {
			if workWaitLabels[wait.Reason] != "" {
				details[wait.Reason] = append(details[wait.Reason], wait.Detail)
			}
		}
		for _, reason := range slices.Sorted(maps.Keys(details)) {
			named := slices.DeleteFunc(details[reason], func(detail string) bool { return detail == "" })
			f.waitFor(WorkPredicateWaits, reason, WorkFromWait, strings.Join(named, ", ")).Known.State = WorkTargetOpen
		}
	}
	return nil
}

// fromDeclared adds what was declared and stands.
func (r *workConditionReader) fromDeclared(ctx context.Context) error {
	rows, err := r.db.ListWorkConditions(ctx, append([]string{}, r.ids...))
	for _, row := range rows {
		r.addDeclared(row)
	}
	return err
}

func (r *workConditionReader) addDeclared(row store.WorkConditionRow) {
	c := r.facts[row.TaskID].waitFor(row.Predicate, row.Target, row.Source, row.Reason)
	c.ID, c.DeclaredBy = row.ID, row.DeclaredBy
}

// readPRTargets reads the pull requests merged is asked of.
func (r *workConditionReader) readPRTargets(ctx context.Context) error {
	var ids []string
	r.each(WorkPredicateMerged, func(_ *WorkFacts, c *WorkConditionFact) { ids = append(ids, c.Target) })
	links, err := r.db.ListWorkLinksOf(ctx, store.WorkLinkPR, ids)
	if err != nil {
		return err
	}
	r.owners = map[string]string{}
	for _, link := range links {
		r.owners[link.ThreadID] = link.TaskID
	}
	r.prs, err = prStatusRows(ctx, r.db, ids)
	return err
}

// prStatusRows are the kept reads of pull requests (WorkPRID), by ID.
func prStatusRows(ctx context.Context, db *store.Store, ids []string) (map[string]store.PRStatusRow, error) {
	numbers := map[string][]int{}
	for _, id := range ids {
		if repo, number, ok := parseWorkPRID(id); ok {
			numbers[repo] = append(numbers[repo], number)
		}
	}
	out := map[string]store.PRStatusRow{}
	for repo, of := range numbers {
		rows, err := db.PRStatuses(ctx, repo, of)
		if err != nil {
			return nil, err
		}
		for number, row := range rows {
			out[WorkPRID(repo, number)] = row
		}
	}
	return out, nil
}

// readCardTargets reads the cards closed, running and decided are asked of,
// and those the pull requests are of.
func (r *workConditionReader) readCardTargets(ctx context.Context) error {
	names := slices.Collect(maps.Values(r.owners))
	r.each("", func(_ *WorkFacts, c *WorkConditionFact) {
		switch c.Predicate {
		case WorkPredicateClosed, WorkPredicateDecided:
			names = append(names, c.Target)
		case WorkPredicateRunning:
			task, _ := splitRunning(c.Target)
			names = append(names, task)
		}
	})
	var err error
	r.cards, err = readWorkCards(ctx, r.db, names)
	return err
}

// readMerges reads the pull requests of the cards running is asked of.
func (r *workConditionReader) readMerges(ctx context.Context) error {
	var tasks []string
	r.each(WorkPredicateRunning, func(_ *WorkFacts, c *WorkConditionFact) {
		task, _ := splitRunning(c.Target)
		tasks = append(tasks, task)
	})
	links, err := r.db.ListWorkLinksOfTasks(ctx, tasks)
	if err != nil {
		return err
	}
	r.merges = map[string][]string{}
	var ids []string
	for _, link := range links {
		if link.Kind == store.WorkLinkPR {
			r.merges[link.TaskID] = append(r.merges[link.TaskID], link.ThreadID)
			ids = append(ids, link.ThreadID)
		}
	}
	rows, err := prStatusRows(ctx, r.db, ids)
	maps.Copy(r.prs, rows)
	return err
}

// readStates reads the state decided is asked of: a card's that is read here
// by its facts alone, another's by its row.
func (r *workConditionReader) readStates(ctx context.Context) error {
	var others []string
	r.each(WorkPredicateDecided, func(_ *WorkFacts, c *WorkConditionFact) {
		if f := r.facts[c.Target]; f == nil {
			others = append(others, c.Target)
		} else if _, known := r.states[c.Target]; !known {
			r.states[c.Target] = r.ownState(f)
		}
	})
	rows, err := r.db.ListWorkItems(ctx, append([]string{}, others...))
	for _, row := range rows {
		item := workOfRow(row)
		state := WorkTargetFact{State: item.State, Behind: slices.Contains(item.Behind, WorkSourceWorker)}
		if item.Rule == WorkRuleCycle {
			state.State = WorkBlocked // by its conditions: nothing of its own
		}
		r.states[row.TaskID] = state
	}
	return err
}

// ownState is a card's state before it waits for anything.
func (r *workConditionReader) ownState(f *WorkFacts) WorkTargetFact {
	own := *f
	own.Conditions = nil
	return WorkTargetFact{State: Derive(own, r.now).State, Behind: f.Away != nil && f.Away.source(r.now, r.opts.Budgets).Behind}
}

// readTicketTimes reads when the tickets of the cards closed is asked of
// were.
func (r *workConditionReader) readTicketTimes(ctx context.Context) error {
	for _, card := range r.cards.byID {
		if _, known := r.tickets[card.Provider]; known || card.Provider == "" {
			continue
		}
		at, err := r.db.GetInstanceValue(ctx, ticketReadKey(card.Provider))
		if err != nil {
			return err
		}
		r.tickets[card.Provider] = storeTime(at)
	}
	return nil
}

// know fills in what is known of each target.
func (r *workConditionReader) know(ctx context.Context) error {
	var err error
	r.each("", func(f *WorkFacts, c *WorkConditionFact) {
		switch c.Predicate {
		case WorkPredicateClosed:
			r.knowClosed(f, c)
		case WorkPredicateMerged:
			r.knowMerged(c)
		case WorkPredicateDecided:
			c.Known = r.states[c.Target]
			c.Label = "a decision on " + c.tie(r.cards.id(c.Target), c.Target)
		case WorkPredicateRunning:
			if err == nil {
				err = r.knowRunning(ctx, c)
			}
		case WorkPredicateReviewedBy:
			c.Label = "a required review of " + shortPR(c.Target)
		case WorkPredicateMergedBy:
			c.Label = c.Reason + " to merge " + shortPR(c.Target)
			c.Reason = ""
		case WorkPredicateWaits:
			c.Label = workWaitLabels[c.Target]
		}
	})
	return err
}

// tie ties a condition to the card it names, nil for none, and gives the name
// to show: the card's key, else what it was named by.
func (c *WorkConditionFact) tie(card *store.WorkTargetCard, name string) string {
	if card == nil {
		return name
	}
	c.OfTask, c.OfKey = card.ID, cmp.Or(strings.TrimSpace(card.RemoteID), card.ID)
	return c.OfKey
}

// closing is the card closed is asked of: of the ticket a ticket names, which
// is its own provider's, else of the ID that was declared.
func (r *workConditionReader) closing(f *WorkFacts, c *WorkConditionFact) *store.WorkTargetCard {
	if c.Source == WorkFromTicket {
		return r.cards.ticket(f.Ticket.Provider, c.Target)
	}
	return r.cards.id(c.Target)
}

// knowClosed is what a ticket's card says of it. A blocker that has no card,
// or whose card does not say, is open as the blocked ticket has it.
func (r *workConditionReader) knowClosed(f *WorkFacts, c *WorkConditionFact) {
	card := r.closing(f, c)
	c.Label = c.tie(card, c.Target) + " to close"
	if card != nil {
		c.Known = WorkTargetFact{State: ticketWord(card), Behind: card.Provider != "" && r.ticketsBehind(card.Provider, r.tickets[card.Provider])}
	}
	if c.Known.State == "" && c.Source == WorkFromTicket {
		c.Known = WorkTargetFact{State: WorkTargetOpen, Behind: r.ticketsBehind(f.Ticket.Provider, f.Ticket.ReadAt)}
	}
}

func (r *workConditionReader) ticketsBehind(provider string, at time.Time) bool {
	return r.opts.Budgets.source(WorkSourceTickets, provider, at, r.now).Behind
}

// ticketWord is open or closed, by the ticket of a card, or the column of a
// card of Legato's own; "" when the ticket does not say.
func ticketWord(card *store.WorkTargetCard) string {
	meta := parseRemoteMeta(card.RemoteMeta)
	closed := strings.EqualFold(card.Column, "Done")
	switch {
	case meta.StaleAt != "":
		return ""
	case card.Provider == BurnliteIntegration:
		closed = meta.RemoteStatus == burnliteClosed || meta.RemoteStatus == burnliteNotPlanned
	case card.Provider != "" && meta.StatusCategory == "":
		return ""
	case card.Provider != "":
		closed = meta.StatusCategory == "done"
	}
	if closed {
		return WorkTargetClosed
	}
	return WorkTargetOpen
}

// shortPR is a pull request's number (#12), as a person reads it.
func shortPR(id string) string {
	if i := strings.LastIndex(id, "#"); i >= 0 {
		return id[i:]
	}
	return id
}

// knowMerged is a pull request as the one cache has it.
func (r *workConditionReader) knowMerged(c *WorkConditionFact) {
	c.Label = shortPR(c.Target) + " to merge"
	if owner := r.owners[c.Target]; owner != "" {
		c.tie(r.cards.id(owner), owner)
	}
	if row, ok := r.prs[c.Target]; ok {
		c.Known = r.prTarget(row)
	}
}

func (r *workConditionReader) prTarget(row store.PRStatusRow) WorkTargetFact {
	return WorkTargetFact{State: row.State, Behind: r.opts.Budgets.source(WorkSourceGitHub, "", storeTime(row.ReadAt), r.now).Behind}
}

// splitRunning is the card and the instance of a running target
// (<task>@<instance>).
func splitRunning(target string) (task, instance string) {
	if i := strings.LastIndex(target, "@"); i >= 0 {
		return target[:i], target[i+1:]
	}
	return target, ""
}

// knowRunning is whether a card's pull requests merged, and the instance
// runs a commit that has them all.
func (r *workConditionReader) knowRunning(ctx context.Context, c *WorkConditionFact) error {
	task, id := splitRunning(c.Target)
	instance, err := workInstance(ctx, r.db, r.opts, id)
	if err != nil {
		return err
	}
	c.Label = c.tie(r.cards.id(task), task) + " to run " + instance.where
	c.Known = r.mergedAll(r.merges[task])
	if c.Known.State != PRMerged {
		return nil
	}
	c.Known.Behind = !instance.here && r.opts.Budgets.source(WorkSourceWorker, id, instance.readAt, r.now).Behind
	contains := true
	for _, pr := range r.merges[task] {
		row := r.prs[pr]
		status, ok := keptStatus(row)
		if row.State != PRMerged {
			continue
		}
		has, known := r.contains(ctx, row.Repo, instance.commit, status.MergeCommit)
		if !ok || !known {
			return nil
		}
		contains = contains && has
	}
	c.Known.Contains = &contains
	return nil
}

func (r *workConditionReader) contains(ctx context.Context, repo, commit, merge string) (has, known bool) {
	if r.opts.Contains == nil || commit == "" || merge == "" {
		return false, false
	}
	return r.opts.Contains(ctx, repo, commit, merge)
}

// mergedAll is merged of pull requests of which one merged and none is open,
// "" when nothing is known of one.
func (r *workConditionReader) mergedAll(ids []string) WorkTargetFact {
	all := WorkTargetFact{}
	for _, id := range ids {
		row, ok := r.prs[id]
		switch {
		case !ok:
			return WorkTargetFact{}
		case row.State == PRMerged && all.State == "":
			all.State = PRMerged
		case row.State == WorkTargetOpen:
			all = WorkTargetFact{State: WorkTargetOpen, Behind: all.Behind || r.prTarget(row).Behind}
		}
	}
	return all
}

// workInstanceFact is a Legato running is asked of: where says it in words,
// readAt when a worker was last heard.
type workInstanceFact struct {
	here   bool
	where  string
	commit string
	readAt time.Time
}

// workInstance is this Legato, or a paired worker; one that is neither has
// no commit.
func workInstance(ctx context.Context, db *store.Store, opts WorkEngineOptions, id string) (workInstanceFact, error) {
	here, err := InstanceID(ctx, db)
	if err != nil {
		return workInstanceFact{}, err
	}
	if id == here {
		return workInstanceFact{here: true, where: "here", commit: strings.TrimSuffix(opts.Commit, "-dirty")}, nil
	}
	fact := workInstanceFact{where: "on " + id}
	workers, err := db.ListWorkers(ctx)
	for _, w := range workers {
		if w.InstanceID != id {
			continue
		}
		fact.where, fact.readAt = "on "+cmp.Or(w.Name, id), storeTime(strValue(w.LastPullAt))
		var advert HandoffAdvert
		if json.Unmarshal([]byte(strValue(w.Advert)), &advert) == nil {
			fact.commit = strings.TrimSuffix(advert.Commit, "-dirty")
		}
	}
	return fact, err
}

// settle gives a card's conditions the answers they had, and leaves out those
// worked out that are met, or that are not known and were not unmet: a
// ticket's blocker alone is worth listing without an answer. It gives the
// declared ones that are met.
func (r *workConditionReader) settle(f *WorkFacts) (met []int64) {
	if row, ok := r.before[f.TaskID]; ok {
		f.lastAnswers(workOfRow(row).Conditions)
	}
	for i := range f.Conditions {
		c := &f.Conditions[i]
		if c.ID != 0 && c.answer() == WorkMet {
			met = append(met, c.ID)
		}
	}
	f.Conditions = slices.DeleteFunc(f.Conditions, func(c WorkConditionFact) bool { return c.ID == 0 && !c.worthListing() })
	return met
}

// worthListing says a condition worked out from facts says something.
func (c *WorkConditionFact) worthListing() bool {
	return c.unmet() || (c.answer() == WorkUnknown && c.Source == WorkFromTicket)
}

// lastAnswers gives a card's conditions the answers they had.
func (f *WorkFacts) lastAnswers(had []WorkCondition) {
	last := map[string]string{}
	for _, c := range had {
		last[conditionKey(c.Predicate, c.Target, c.On)] = c.Answer
	}
	for i := range f.Conditions {
		c := &f.Conditions[i]
		c.Last = last[conditionKey(c.Predicate, c.Target, c.On)]
	}
}

func conditionKey(predicate, target, on string) string {
	return strings.Join([]string{predicate, target, on}, "\n")
}

// findCycles says the loop of conditions each card is in, if one.
func (r *workConditionReader) findCycles(ctx context.Context) error {
	graph, err := r.graph(ctx)
	if err != nil {
		return err
	}
	for _, id := range r.ids {
		r.facts[id].Cycle = graph.cycle(id)
	}
	return nil
}

// graph is what waits for what: the unmet conditions of the cards read here,
// and of every other as its row has them, and each card's own stack. An
// archived card's, or one's away on a worker, hold nothing up.
func (r *workConditionReader) graph(ctx context.Context) (workGraph, error) {
	graph := workGraph{}
	for _, id := range r.ids {
		graph.add(id, r.facts[id].Card.Key, unmetOf(r.facts[id].conditions()))
	}
	err := r.addKept(ctx, graph, func(item WorkItem) []WorkCondition {
		if r.facts[item.TaskID] != nil {
			return nil
		}
		return item.Conditions
	})
	if err != nil {
		return nil, err
	}
	return graph, r.addStacks(ctx, graph)
}

// addKept takes in which of the conditions that items' rows have count.
func (r *workConditionReader) addKept(ctx context.Context, graph workGraph, which func(WorkItem) []WorkCondition) error {
	rows, err := r.db.ListWaitingWorkItems(ctx)
	if err != nil {
		return err
	}
	away, err := r.db.ListAwayTasks(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if item := workOfRow(row); !isAway(away, item.TaskID) {
			graph.add(item.TaskID, item.Key, unmetOf(which(item)))
		}
	}
	return nil
}

// addStacks takes in how each card's own pull requests stand on each other:
// of those read here by their facts, of the others as last read.
func (r *workConditionReader) addStacks(ctx context.Context, graph workGraph) error {
	others, err := r.otherStacks(ctx)
	if err != nil {
		return err
	}
	for _, facts := range []map[string]*WorkFacts{r.facts, others} {
		for _, id := range slices.Sorted(maps.Keys(facts)) {
			graph.addStack(facts[id].openPRs())
		}
	}
	return nil
}

// otherStacks are the open pull requests of the cards that are not read here,
// with their bases.
func (r *workConditionReader) otherStacks(ctx context.Context) (map[string]*WorkFacts, error) {
	rows, err := r.db.ListLinkedOpenPRs(ctx)
	if err != nil {
		return nil, err
	}
	others := &workConditionReader{db: r.db, facts: map[string]*WorkFacts{}}
	for _, row := range rows {
		status, ok := keptStatus(row.PRStatusRow)
		if !ok || r.facts[row.TaskID] != nil {
			continue
		}
		if others.facts[row.TaskID] == nil {
			others.facts[row.TaskID] = &WorkFacts{TaskID: row.TaskID}
			others.ids = append(others.ids, row.TaskID)
		}
		f := others.facts[row.TaskID]
		f.PRs = append(f.PRs, WorkPRFact{Repo: status.Repo, Number: status.Number, State: WorkTargetOpen, HeadBranch: status.HeadBranch, BaseBranch: status.BaseBranch})
	}
	return others.facts, others.fillBases(ctx)
}
