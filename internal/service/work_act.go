package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// Acting on a decision (LEG-745). A press reads the decision's sources again
// first, and is refused when it no longer holds, with the state the item is
// in. One that holds is kept as waiting for the truth: the row leaves by its
// predicate alone, whatever was pressed. What is done about a decision is
// done elsewhere: GitHub's page, or the endpoints its thread has. Legato
// itself merges and reviews nothing.

const (
	// workActWaits is how long what was pressed is shown as waiting without
	// the truth changing.
	workActWaits = 10 * time.Minute
	// workActReadEvery is how often a pull request that was opened to be
	// merged or reviewed is read, for workActReadFor, and workActReadFailed
	// how long until a read that failed is tried again.
	workActReadEvery  = 15 * time.Second
	workActReadFor    = 5 * time.Minute
	workActReadFailed = time.Minute
	// WorkActReadTick is how often it is looked for what is due (ReadWaiting).
	WorkActReadTick = 5 * time.Second
	// workActReads is how many pull requests one press reads at a time.
	workActReads = 10
	// workActReadWait is how long a press waits for GitHub in all.
	workActReadWait = 15 * time.Second
	// actReadAgain and actReadsAgain are how long until GitHub is asked again
	// whether a pull request merges while it works that out, and how often.
	actReadAgain  = 1500 * time.Millisecond
	actReadsAgain = 2
	maxActChoice  = 200
)

var (
	// ErrActInvalid is an act on no decision, or a choice it does not have.
	ErrActInvalid = errors.New("no such act")
	// ErrActNotAllowed is a caller who may not act on a decision.
	ErrActNotAllowed = errors.New("may not act on it")
	// ErrActSource is a decision whose sources cannot be read now, so that
	// nobody can say whether it holds.
	ErrActSource = errors.New("could not be read")
)

// WorkActMoved is a decision that no longer holds: why, and the item as it is.
type WorkActMoved struct {
	Why  string
	Item WorkItem
}

func (m *WorkActMoved) Error() string { return m.Why }

// WorkAct is a press of a decision's button.
type WorkAct struct {
	// Decision is its ID; Revision the item's as the caller has it, which may
	// be an earlier one of the same decision.
	Decision string `json:"decision"`
	Revision int64  `json:"revision"`
	// Verb is the words that were pressed, "" for any: a merge named after
	// other failing checks than it now is, is not the one that was pressed.
	Verb string `json:"verb"`
	// Choice is the choice that is taken, "" for none.
	Choice string `json:"choice"`
	// Check only reads, and keeps nothing as waiting.
	Check bool `json:"check"`
}

// WorkActed is a decision that holds, as its item is.
type WorkActed struct {
	TaskID   string       `json:"task_id"`
	Decision WorkDecision `json:"decision"`
	Item     WorkItem     `json:"item"`
}

// WorkWaiting is what was pressed of a decision, until the truth changes or it
// is until: the decision is shown as it was then.
type WorkWaiting struct {
	ID    int64     `json:"id"`
	Since time.Time `json:"since"`
	Until time.Time `json:"until"`
	// Text says what was done and when the row leaves.
	Text   string `json:"text"`
	Choice string `json:"choice,omitempty"`
}

// Act reads again what a decision rests on. One that holds is kept as waiting,
// unless it is only checked; one that does not is a *WorkActMoved. Pressing
// again, here or elsewhere, waits from then on.
func (e *WorkEngine) Act(ctx context.Context, by WorkCaller, taskID string, act WorkAct) (*WorkActed, error) {
	if err := act.check(by); err != nil {
		return nil, err
	}
	card, err := e.conditionCard(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if err := e.refuseLate(ctx); err != nil {
		return nil, err
	}
	item, d, err := e.reread(ctx, card.ID, act)
	if err != nil {
		return nil, err
	}
	if err := e.keepAct(ctx, by, item, d, act); err != nil {
		return nil, err
	}
	err = e.join(ctx, item)
	return &WorkActed{TaskID: item.TaskID, Decision: *item.decision(d.ID), Item: *item}, err
}

// check refuses a press that nobody may make. The Reeve and agents have calls
// of their own; none of them decides.
func (act WorkAct) check(by WorkCaller) error {
	if by.Kind != WorkFromOperator {
		return fmt.Errorf("%w: the operator decides", ErrActNotAllowed)
	}
	if act.Decision == "" || len(act.Decision) > keptWorkText || len(act.Choice) > maxActChoice {
		return fmt.Errorf("%w: name the decision", ErrActInvalid)
	}
	return nil
}

// refuseLate refuses to act on states that are not worked out.
func (e *WorkEngine) refuseLate(ctx context.Context) error {
	swept, err := e.lastSweep(ctx)
	if err == nil && swept.Late {
		err = fmt.Errorf("where this work stands %w: Legato works out no states now", ErrActSource)
	}
	return err
}

// Unact takes a press back: what it was to do was not done. Another since
// stands.
func (e *WorkEngine) Unact(ctx context.Context, by WorkCaller, taskID string, id int64) error {
	if by.Kind != WorkFromOperator {
		return fmt.Errorf("%w: the operator decides", ErrActNotAllowed)
	}
	card, err := e.conditionCard(ctx, taskID)
	if err != nil {
		return err
	}
	dropped, err := e.db.DropWorkAct(ctx, card.ID, id)
	if dropped {
		e.tellActed(ctx, card.ID)
	}
	return err
}

// reread is an item, and the decision of it that is pressed, once what that
// rests on was read again.
func (e *WorkEngine) reread(ctx context.Context, taskID string, act WorkAct) (*WorkItem, *WorkDecision, error) {
	f, state, err := e.readAgain(ctx, taskID, act.Decision)
	if err != nil {
		return nil, nil, err
	}
	// What was read is worked out again, whether or not the decision holds.
	e.conditionsChanged(taskID)
	item, err := e.itemNow(ctx, f, *state)
	if err != nil {
		return nil, nil, err
	}
	d := state.decision(act.Decision)
	switch {
	case d == nil || (act.Verb != "" && d.Kind == WorkDecideMerge && d.Verb != act.Verb):
		moved := &WorkActMoved{Why: f.movedOn(act.Decision, state), Item: *item}
		if err := e.join(ctx, &moved.Item); err != nil {
			return nil, nil, err
		}
		return nil, nil, moved
	case item.restsOnBehind(d):
		return nil, nil, fmt.Errorf("%s %w: it is as last known", listed(item.Behind), ErrActSource)
	}
	return item, d, nil
}

// readAgain is an item's facts, and its state, once the pull requests that a
// decision of it rests on were read.
func (e *WorkEngine) readAgain(ctx context.Context, taskID, decision string) (*WorkFacts, *WorkState, error) {
	f, err := e.Facts(ctx, taskID)
	if err != nil {
		return nil, nil, err
	}
	state := Derive(*f, e.opts.Now())
	reads := f.readsFor(state.decision(decision), decision)
	if reads == nil {
		return f, &state, nil
	}
	if err := e.readDecided(ctx, f, reads); err != nil {
		return nil, nil, err
	}
	if f, err = e.Facts(ctx, taskID); err != nil {
		return nil, nil, err
	}
	state = Derive(*f, e.opts.Now())
	return f, &state, nil
}

// itemNow is an item in the state its facts have it in now, which its row may
// not say yet.
func (e *WorkEngine) itemNow(ctx context.Context, f *WorkFacts, state WorkState) (*WorkItem, error) {
	now := e.opts.Now()
	item := &WorkItem{TaskID: f.TaskID}
	kept, err := e.Get(ctx, f.TaskID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if kept != nil {
		item = kept
	}
	item.Key, item.Title, item.Column = f.Card.Key, f.Card.Title, f.Card.Column
	item.WorkState, item.Behind, item.AsOf = state, behindSources(f.Sources(now, e.opts.Budgets)), now.UTC()
	return item, nil
}

// decision is a state's decision of an ID, nil for none.
func (s *WorkState) decision(id string) *WorkDecision {
	if s.Decision != nil && s.Decision.ID == id {
		return s.Decision
	}
	for i := range s.Also {
		if s.Also[i].ID == id {
			return &s.Also[i]
		}
	}
	return nil
}

// readsFor is the decision whose pull requests a press reads, nil for none: d,
// or the one it was of a pull request of the item, which may hold after all.
func (f *WorkFacts) readsFor(d *WorkDecision, id string) *WorkDecision {
	if d == nil {
		kind, _, _ := strings.Cut(id, ":")
		d = &WorkDecision{ID: id, Kind: kind}
		if pr := f.prNamed(d.thread()); pr == nil || !pr.open() {
			return nil
		}
	}
	if f.Away == nil && (d.GitHub || slices.Contains(workDecisionRests[d.Kind], WorkSourceGitHub)) {
		return d
	}
	return nil
}

// readDecided reads the pull requests a decision rests on: its own, and those
// of its item that are behind.
func (e *WorkEngine) readDecided(ctx context.Context, f *WorkFacts, d *WorkDecision) error {
	if e.opts.ReadPR == nil {
		return fmt.Errorf("GitHub %w: this Legato process does not read it", ErrActSource)
	}
	ctx, cancel := context.WithTimeout(ctx, workActReadWait)
	defer cancel()
	if err := e.readAll(ctx, e.toRead(f, d)); err != nil {
		return fmt.Errorf("GitHub %w: %w", ErrActSource, err)
	}
	return nil
}

// readAll reads pull requests, workActReads at a time.
func (e *WorkEngine) readAll(ctx context.Context, targets []string) error {
	slots, failed := make(chan struct{}, workActReads), make(chan error, len(targets))
	for _, target := range targets {
		go func() {
			select {
			case slots <- struct{}{}:
				failed <- e.readSettled(ctx, target)
				<-slots
			case <-ctx.Done():
				failed <- ctx.Err()
			}
		}()
	}
	var err error
	for range targets {
		err = errors.Join(err, <-failed)
	}
	return err
}

// toRead are the open pull requests a press of a decision reads.
func (e *WorkEngine) toRead(f *WorkFacts, d *WorkDecision) []string {
	now, own := e.opts.Now(), f.prNamed(d.thread())
	var read []string
	for _, pr := range f.openPRs() {
		if pr == own || own == nil || e.opts.Budgets.source(WorkSourceGitHub, "", pr.ReadAt, now).Behind {
			read = append(read, pr.id())
		}
	}
	return read
}

// readSettled reads a pull request, and again while GitHub works out whether
// it merges, which its first read may only have asked it to.
func (e *WorkEngine) readSettled(ctx context.Context, target string) error {
	again := e.opts.ReadPRAgain
	if again == 0 {
		again = actReadAgain
	}
	for try := 0; ; try++ {
		if err := e.readPRNow(ctx, target); err != nil {
			return err
		}
		if unsettled, err := e.mergeUnsettled(ctx, target); err != nil || !unsettled || try == actReadsAgain {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(again):
		}
	}
}

// mergeUnsettled says GitHub still works out whether an open pull request
// merges, as it was last read.
func (e *WorkEngine) mergeUnsettled(ctx context.Context, target string) (bool, error) {
	rows, err := prStatusRows(ctx, e.db, []string{target})
	status, known := keptStatus(rows[target])
	return known && status.State == "open" && status.unsettledMerge(), err
}

// movedOn says why a decision no longer holds: what became of its pull
// request, else where the item is.
func (f *WorkFacts) movedOn(id string, state *WorkState) string {
	_, thread, _ := strings.Cut(id, ":")
	pr := f.prNamed(thread)
	now := nameOr(state.Reason, words(state.State))
	if d := state.decision(id); d != nil {
		return "It changed: " + d.Reason
	}
	switch {
	case pr == nil:
	case pr.Verdict.State == PRMerged:
		return pr.name() + " was merged"
	case pr.Verdict.State == PRClosed:
		return pr.name() + " was closed without merging"
	case pr.Verdict.State != PRReady:
		return fmt.Sprintf("%s changed: %s", pr.name(), lowerFirst(pr.Verdict.Label))
	}
	return "No longer: " + lowerFirst(now)
}

// keepAct keeps a press as waiting, and tells everyone of it.
func (e *WorkEngine) keepAct(ctx context.Context, by WorkCaller, item *WorkItem, d *WorkDecision, act WorkAct) error {
	if act.Check {
		return nil
	}
	label, known := "", len(d.Choices) == 0
	for _, choice := range d.Choices {
		if choice.ID == act.Choice {
			label, known = choice.Label, true
		}
	}
	if act.Choice != "" && !known {
		return fmt.Errorf("%w: %s has no choice %q", ErrActInvalid, d.Verb, plainText(act.Choice))
	}
	if act.Choice == "" && !d.opensGitHub() {
		return nil // it is only opened: nothing was done yet
	}
	if _, err := e.db.KeepWorkAct(ctx, store.WorkActRow{TaskID: item.TaskID, Decision: d.ID, Kind: d.Kind, Choice: act.Choice, Label: label,
		ActedBy: by.Kind, ActedAt: e.opts.Now().UTC().Format(time.RFC3339)}); err != nil {
		return err
	}
	log.Printf("work items: %s: %s pressed %s %s", item.TaskID, by.Kind, d.ID, act.Choice)
	e.tellActed(ctx, item.TaskID)
	return nil
}

// opensGitHub says a decision is taken on GitHub.
func (d *WorkDecision) opensGitHub() bool {
	return d.Kind == WorkDecideMerge || d.Kind == WorkDecideReview
}

// tellActed says an item is served otherwise: its row is as it was, read when
// it was.
func (e *WorkEngine) tellActed(ctx context.Context, taskID string) {
	revision, err := e.db.WorkRevision(ctx)
	// codeeval-ignore lost-errors/log-and-continue: the change is still told, with no revision; the engine's next write tells its revision
	if err != nil {
		log.Printf("work items: %s: %v", taskID, err)
	}
	e.publish(events.WorkItemsChangedPayload{TaskIDs: []string{taskID}, Revision: revision})
}

// workActs are what was pressed and still waits, by card and decision.
type workActs map[[2]string]store.WorkActRow

// acts are those that wait now.
func (e *WorkEngine) acts(ctx context.Context) (workActs, error) {
	rows, err := e.db.ListWorkActs(ctx)
	acts := workActs{}
	for _, row := range rows {
		if actWaits(row, e.opts.Now(), workActWaits) {
			acts[[2]string{row.TaskID, row.Decision}] = row
		}
	}
	return acts, err
}

// actWaits says a press is no older than so long.
func actWaits(row store.WorkActRow, now time.Time, long time.Duration) bool {
	return now.Before(storeTime(row.ActedAt).Add(long))
}

// waiting is what is served of a decision's press, nil for none.
func (acts workActs) waiting(item *WorkItem, d *WorkDecision) *WorkWaiting {
	row, ok := acts[[2]string{item.TaskID, d.ID}]
	if !ok {
		return nil
	}
	at := storeTime(row.ActedAt)
	return &WorkWaiting{ID: row.ID, Since: at, Until: at.Add(workActWaits), Choice: row.Choice, Text: d.waitsFor(row)}
}

// workLeaves say when a row leaves, by what clears its decision.
var workLeaves = map[string]string{
	workClearedVerdict: "the plan has your verdict", workClearedAnswered: "it is answered", workClearedDecided: "it is decided", workClearedBrief: "the brief is worked through",
	workClearedSettled: "the step goes on", workClearedUnstuck: "the review goes on", workClearedHome: "the handoff closes", workClearedProgress: "the work moves",
	workClearedCycle: "the loop is broken", workClearedAway: "its worker moves on",
}

// waitsFor says what was pressed, and when the row leaves.
func (d *WorkDecision) waitsFor(row store.WorkActRow) string {
	_, number, _ := strings.Cut(d.thread(), "#")
	switch d.Kind {
	case WorkDecideMerge:
		return "Opened on GitHub. This row leaves when GitHub says #" + number + " is merged."
	case WorkDecideReview:
		return "Opened on GitHub. This row leaves when GitHub says you reviewed #" + number + "."
	}
	return nameOr(row.Label, "Your choice") + ": sent. This row leaves when " + nameOr(workLeaves[d.ClearedWhen], "that is done") + "."
}

// dropActed drops the presses whose decision ended, as these facts have it,
// and those that waited long enough.
func (c *workCompute) dropActed() {
	computed := map[string]*WorkComputed{}
	for i := range c.computed {
		computed[c.computed[i].Item.TaskID] = &c.computed[i]
	}
	for _, row := range c.acts {
		done := computed[row.TaskID]
		ended := (done != nil && done.ended(row)) || slices.Contains(c.write.Gone, row.TaskID)
		if ended || !actWaits(row, c.now, workActWaits) {
			c.write.Acted, c.acted = append(c.write.Acted, row.ID), append(c.acted, row.TaskID)
		}
	}
}

// ended says the decision of a press is gone, and not only until GitHub has
// worked out whether the item's pull requests merge, which it does of each
// again whenever another merges.
func (done *WorkComputed) ended(row store.WorkActRow) bool {
	d := WorkDecision{ID: row.Decision, Kind: row.Kind}
	return done.Item.decision(d.ID) == nil && !(d.opensGitHub() && done.Facts.settling(d.thread()))
}

// settling says a pull request waits for GitHub alone, which still works one
// of the item's out.
func (f *WorkFacts) settling(id string) bool {
	pr := f.prNamed(id)
	if pr == nil || !pr.open() || !slices.Contains([]string{PRUnknown, PRRechecking, PRReady, PRNeedsReview, PRFailing}, pr.Verdict.State) {
		return false
	}
	return slices.ContainsFunc(f.openPRs(), func(pr *WorkPRFact) bool { return prSettling(pr.Verdict.State) || pr.MergeState == githubMergeUnknown })
}

// ReadWaiting reads the pull requests that were opened to be merged or
// reviewed, each every 15 seconds for 5 minutes, while the press waits: not
// those of cards away, which their workers read. One process's alone,
// WorkActReadTick apart.
func (e *WorkEngine) ReadWaiting(ctx context.Context) {
	if e.opts.ReadPR == nil {
		return
	}
	rows, err := e.actsHere(ctx)
	if err != nil {
		log.Printf("work items: the pull requests that were opened: %v", err)
		return
	}
	now := e.opts.Now()
	due := openedPRs(rows, now)
	for _, target := range slices.Sorted(maps.Keys(due)) {
		if next, read := e.actReads[target]; read {
			due[target] = next
		}
		if !now.Before(due[target]) {
			due[target] = now.Add(e.readOpened(ctx, target))
		}
	}
	e.actReads = due
}

// actsHere are the presses that are kept, of cards that are not away.
func (e *WorkEngine) actsHere(ctx context.Context) ([]store.WorkActRow, error) {
	rows, err := e.db.ListWorkActs(ctx)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	away, err := e.db.ListAwayTasks(ctx)
	return slices.DeleteFunc(rows, func(row store.WorkActRow) bool {
		return slices.ContainsFunc(away, func(a store.AwayTask) bool { return a.TaskID == row.TaskID })
	}), err
}

// openedPRs are the pull requests that were opened within workActReadFor, and
// when each is first due to be read.
func openedPRs(rows []store.WorkActRow, now time.Time) map[string]time.Time {
	due := map[string]time.Time{}
	for _, row := range rows {
		d := WorkDecision{ID: row.Decision, Kind: row.Kind}
		if _, _, ok := parseWorkPRID(d.thread()); ok && d.opensGitHub() && actWaits(row, now, workActReadFor) {
			due[d.thread()] = storeTime(row.ActedAt).Add(workActReadEvery)
		}
	}
	return due
}

// readOpened reads a pull request that was opened, and says how long until it
// is due again.
func (e *WorkEngine) readOpened(ctx context.Context, target string) time.Duration {
	if err := e.readSettled(ctx, target); err != nil {
		log.Printf("work items: reading %s, which was opened: %v", target, err)
		return workActReadFailed
	}
	return workActReadEvery
}
