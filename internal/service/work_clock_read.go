package service

import (
	"context"
	"slices"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// The facts of the progress clock (LEG-741), read with the others: what each
// agent did last, what the author of each loop was told, how long checks run,
// and what was done about stalls.

// workSessions are the sessions that run or are interrupted.
type workSessions struct {
	byID map[int]store.AgentSession
	main map[string]store.AgentSession
	all  []store.AgentSession
}

// readSessions reads them once for a read of facts.
func (r *workFactsReader) readSessions(ctx context.Context, _ []string) error {
	running, err := r.db.ListAgentSessions(ctx)
	if err != nil {
		return err
	}
	interrupted, err := r.db.ListInterruptedAgentSessions(ctx)
	if err != nil {
		return err
	}
	r.sessions = workSessions{byID: map[int]store.AgentSession{}, main: map[string]store.AgentSession{}, all: append(running, interrupted...)}
	for _, s := range r.sessions.all {
		r.sessions.byID[s.ID] = s
		if _, known := r.sessions.main[s.TaskID]; !known && (s.Slot == store.SlotMain || s.Slot == "") {
			r.sessions.main[s.TaskID] = s // one that runs comes first
		}
	}
	return nil
}

// workAgentState is what a session is, of one that something waits on.
func workAgentState(s store.AgentSession) string {
	if s.Status == "running" {
		return WorkAgentRunning
	}
	return WorkAgentInterrupted
}

// noStarts says nothing tells since when a session's tool call runs: no
// bridge is bound, or the tool is one whose own endpoint does not say.
func noStarts(s store.AgentSession) bool {
	return s.ChimeraEndpoint == nil || (s.AgentKind != "claude-code" && s.AgentKind != "codex" && !isACPAgentKind(s.AgentKind) && !isPiAgentKind(s.AgentKind))
}

// sessionSince is since when a session does what it does.
func sessionSince(s store.AgentSession) time.Time {
	if s.Status != "running" && s.EndedAt != nil {
		return storeTime(*s.EndedAt)
	}
	return storeTime(firstNonEmpty(s.ActivityAt, s.StartedAt))
}

// stepAgent is the agent a step waits for, with the attempt it is at.
func (r *workFactsReader) stepAgent(view *store.WorkflowRunView, step *WorkStepFact) {
	for _, a := range slices.Backward(view.Attempts) {
		if a.Path == step.Path && a.Status == step.Status {
			step.Attempt, step.Agent = a.ID, r.attemptAgent(a)
			return
		}
	}
}

// attemptAgent is the agent of an attempt, gone when no session of it runs or
// can be resumed.
func (r *workFactsReader) attemptAgent(a store.WorkflowStepAttempt) *WorkStepAgentFact {
	session, ok := r.attemptSession(a)
	if !ok {
		return &WorkStepAgentFact{TaskID: a.TaskID, State: WorkAgentGone, Since: r.goneSince(a)}
	}
	since := sessionSince(session)
	if began := storeTime(a.StartedAt); began.After(since) {
		since = began
	}
	fact := &WorkStepAgentFact{TaskID: session.TaskID, Slot: session.Slot, ExecutionID: session.ExecutionID, State: workAgentState(session), Activity: session.Activity, Since: since,
		Unreported: session.ActivityAt == "", LastToolAt: storeTime(session.LastToolAt)}
	if fact.State == WorkAgentInterrupted && session.Slot != store.SlotMain {
		fact.State = WorkAgentGone // only a main slot's agent can be resumed
	}
	return fact
}

// attemptSession is the session an attempt's agent runs in, or was
// interrupted in: its own, else its task's main one.
func (r *workFactsReader) attemptSession(a store.WorkflowStepAttempt) (store.AgentSession, bool) {
	if a.AgentSessionID != nil {
		if own, known := r.sessions.byID[*a.AgentSessionID]; known {
			return own, true
		}
		if attemptInNamedSlot(context.Background(), r.db, a) {
			return store.AgentSession{}, false
		}
	}
	session, ok := r.sessions.main[a.TaskID]
	return session, ok
}

// goneSince is when an attempt's agent ended, its start when that is not
// known.
func (r *workFactsReader) goneSince(a store.WorkflowStepAttempt) time.Time {
	if a.AgentSessionID != nil {
		if ended, err := r.db.GetAgentSessionByID(context.Background(), *a.AgentSessionID); err == nil && ended.EndedAt != nil {
			return storeTime(*ended.EndedAt)
		}
	}
	return storeTime(a.StartedAt)
}

// endsOnEnd says a step waits only for its agent to end.
func endsOnEnd(step store.WorkflowStep) bool {
	return slices.Equal(waitSignals(step), []string{workflowengine.SignalEnded})
}

// readLoopAuthors reads what the open loops' authors were told and do.
func (r *workFactsReader) readLoopAuthors(ctx context.Context, _ []string) error {
	var ids []string
	for id, rec := range r.loops {
		if rec.State == store.ReviewLoopOpenState {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	rows, err := r.db.ListWorkLoopItems(ctx, ids)
	if err != nil {
		return err
	}
	items := map[string][]store.WorkLoopItem{}
	for _, item := range rows {
		items[item.LoopID] = append(items[item.LoopID], item)
	}
	for _, f := range r.facts {
		for i := range f.Loops {
			if loop := &f.Loops[i]; loop.Open && r.loops[loop.ID] != nil {
				r.addAuthor(loop, r.loops[loop.ID], items[loop.ID])
			}
		}
	}
	return nil
}

func (r *workFactsReader) addAuthor(loop *WorkLoopFact, rec *store.ReviewLoop, items []store.WorkLoopItem) {
	for _, item := range items {
		loop.addItem(rec.Pass, item)
	}
	if rec.AuthorTask != "" {
		loop.Author = r.author(rec.AuthorTask)
	}
}

// addItem counts an item of a loop at a pass: whether its author answered it,
// and what it was told of.
func (loop *WorkLoopFact) addItem(pass int, item store.WorkLoopItem) {
	if item.Kind == ItemCheck && item.Delivered && item.Answer != AnswerReplied {
		loop.told(WorkToldFact{PR: item.PR, Head: item.SourceID, Since: storeTime(firstNonEmpty(item.ToldAt, item.CreatedAt))})
	}
	current := item.Pass == pass || (routedItem(item.Kind) && item.Answer == "")
	switch {
	case item.Kind == ItemNit || !current:
	case item.Answer == "":
		loop.OpenAnswers++
	default:
		loop.Answered++
	}
}

// author is the agent of a loop's author task.
func (r *workFactsReader) author(task string) *WorkAuthorFact {
	s, ok := r.sessions.main[task]
	if !ok {
		return &WorkAuthorFact{TaskID: task, State: WorkAgentGone}
	}
	return &WorkAuthorFact{TaskID: task, ExecutionID: s.ExecutionID, State: workAgentState(s), Activity: s.Activity, WorkToolFact: toolFact(s), ActivityAt: sessionSince(s),
		Waits: s.Status == "running" && (s.ReeveWaitSince != "" || s.OpenItems > s.OpenDoneItems)}
}

// toolFact is what a session's tool calls say of its progress.
func toolFact(s store.AgentSession) WorkToolFact {
	return WorkToolFact{LastToolAt: storeTime(s.LastToolAt), ToolSince: storeTime(s.ToolSince), Gate: s.HookGate, NoStarts: noStarts(s)}
}

// told keeps the newest of the checks of a pull request at a head.
func (loop *WorkLoopFact) told(t WorkToldFact) {
	for i := range loop.Told {
		if loop.Told[i].PR == t.PR && loop.Told[i].Head == t.Head {
			if t.Since.After(loop.Told[i].Since) {
				loop.Told[i].Since = t.Since
			}
			return
		}
	}
	loop.Told = append(loop.Told, t)
}

// readStallActs reads what was done about the cards' stalls.
func (r *workFactsReader) readStallActs(ctx context.Context, ids []string) error {
	acts, err := r.db.ListWorkStallActs(ctx, ids)
	for _, a := range acts {
		if f := r.facts[a.TaskID]; f != nil {
			f.StallActs = append(f.StallActs, WorkStallActFact{Key: a.StallKey, Kind: a.Kind, Act: a.Act, By: a.DoneBy, At: storeTime(a.At), MovedAt: storeTime(a.MovedAt)})
		}
	}
	return err
}

// runningChecks are the check runs of a pull request under way, with how long
// each usually takes.
func runningChecks(status PRStatus, taken map[string][]int64) []WorkCheckFact {
	var out []WorkCheckFact
	for _, c := range status.Checks {
		if c.State == CheckPending && c.StartedAt != nil {
			out = append(out, WorkCheckFact{Name: c.Name, StartedAt: c.StartedAt.UTC(), Usual: medianSeconds(taken[c.Name])})
		}
	}
	return out
}

// medianSeconds is the median of what runs took, 0 for none.
func medianSeconds(taken []int64) time.Duration {
	if len(taken) == 0 {
		return 0
	}
	sorted := slices.Sorted(slices.Values(taken))
	middle := len(sorted) / 2
	median := sorted[middle]
	if len(sorted)%2 == 0 {
		median = (sorted[middle-1] + sorted[middle]) / 2
	}
	return time.Duration(median) * time.Second
}

// setClock gives facts what the engine knows: the limits, the sources past
// their budgets, the stall each item was kept with, and since when a reviewer
// slot is free.
func (e *WorkEngine) setClock(ctx context.Context, facts map[string]*WorkFacts, before map[string]store.WorkItemRow, now time.Time) error {
	limits := WorkLimits{PassTimeout: e.opts.PassTimeout}
	if e.opts.StallMultiplier != nil {
		limits.Multiplier = e.opts.StallMultiplier(ctx)
	}
	free, err := e.reviewerSlotFreeSince(ctx)
	if err != nil {
		return err
	}
	for id, f := range facts {
		f.Limits, f.Behind, f.StalledBy = limits, behindSources(f.Sources(now, e.opts.Budgets)), stalledBy(before[id])
		if !free.IsZero() {
			f.setFreeSlot(free)
		}
	}
	return nil
}

// stalledBy is the stall a row was kept with, "" for none.
func stalledBy(row store.WorkItemRow) string {
	if stall := workOfRow(row).Stall; stall != nil {
		return stall.Key
	}
	return ""
}

// setFreeSlot says a reviewer slot is free since free, to the passes that wait
// for one: since they do, when that is later.
func (f *WorkFacts) setFreeSlot(free time.Time) {
	for i := range f.Loops {
		loop := &f.Loops[i]
		if !loop.Open || loop.Phase != ReviewPhaseWaitingForReviewer {
			continue
		}
		loop.SlotFreeSince = free
		if loop.WaitingSince.After(free) {
			loop.SlotFreeSince = loop.WaitingSince
		}
	}
}

// reviewerSlotFreeSince is since when a reviewer slot is free at the latest:
// the last pass to end freed one. Zero while none is, or that is not known.
func (e *WorkEngine) reviewerSlotFreeSince(ctx context.Context) (time.Time, error) {
	if e.opts.ReviewSlots <= 0 {
		return time.Time{}, nil
	}
	busy, err := e.db.ReviewPassesInFlight(ctx)
	if err != nil || busy >= e.opts.ReviewSlots {
		return time.Time{}, err
	}
	at, err := e.db.LastReviewPassEnded(ctx)
	if ended := storeTime(at); !ended.IsZero() {
		return ended, err
	}
	return time.Unix(0, 0).UTC(), err // none ever ended: the pass's own wait counts
}
