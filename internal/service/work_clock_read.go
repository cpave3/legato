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
	return s.ChimeraEndpoint == nil || (s.AgentKind != "claude-code" && s.AgentKind != "codex")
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
		if a.Path != step.Path || a.Status != step.Status {
			continue
		}
		step.Attempt = a.ID
		session, ok := r.sessions.main[a.TaskID]
		if a.AgentSessionID != nil {
			if own, known := r.sessions.byID[*a.AgentSessionID]; known {
				session, ok = own, true
			} else if attemptInNamedSlot(context.Background(), r.db, a) {
				ok = false
			}
		}
		step.Agent = &WorkStepAgentFact{TaskID: a.TaskID, State: WorkAgentGone, Since: storeTime(a.StartedAt)}
		if ok {
			since := sessionSince(session)
			if began := storeTime(a.StartedAt); began.After(since) {
				since = began
			}
			step.Agent = &WorkStepAgentFact{TaskID: session.TaskID, Slot: session.Slot, ExecutionID: session.ExecutionID, State: workAgentState(session), Activity: session.Activity, Since: since,
				Unreported: session.ActivityAt == "", LastToolAt: storeTime(session.LastToolAt)}
		} else if a.AgentSessionID != nil {
			if ended, err := r.db.GetAgentSessionByID(context.Background(), *a.AgentSessionID); err == nil && ended.EndedAt != nil {
				step.Agent.Since = storeTime(*ended.EndedAt)
			}
		}
		// Only a main slot's agent can be resumed.
		if step.Agent.State == WorkAgentInterrupted && session.Slot != store.SlotMain {
			step.Agent.State = WorkAgentGone
		}
		return
	}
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
		if item.Kind == ItemCheck && item.Delivered && item.Answer != AnswerReplied {
			loop.told(WorkToldFact{PR: item.PR, Head: item.SourceID, Since: storeTime(firstNonEmpty(item.ToldAt, item.CreatedAt))})
		}
		current := item.Pass == rec.Pass || (routedItem(item.Kind) && item.Answer == "")
		switch {
		case item.Kind == ItemNit || !current:
		case item.Answer == "":
			loop.OpenAnswers++
		default:
			loop.Answered++
		}
	}
	if rec.AuthorTask == "" {
		return
	}
	loop.Author = &WorkAuthorFact{TaskID: rec.AuthorTask, State: WorkAgentGone}
	if s, ok := r.sessions.main[rec.AuthorTask]; ok {
		loop.Author = &WorkAuthorFact{TaskID: rec.AuthorTask, ExecutionID: s.ExecutionID, State: workAgentState(s), Activity: s.Activity, ActivityAt: sessionSince(s),
			LastToolAt: storeTime(s.LastToolAt), ToolSince: storeTime(s.ToolSince), Gate: s.HookGate,
			NoStarts: noStarts(s), Waits: s.Status == "running" && (s.ReeveWaitSince != "" || s.OpenItems > s.OpenDoneItems)}
	}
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
		f.Limits, f.Behind = limits, behindSources(f.Sources(now, e.opts.Budgets))
		if row, ok := before[id]; ok {
			if stall := workOfRow(row).Stall; stall != nil {
				f.StalledBy = stall.Key
			}
		}
		for i := range f.Loops {
			if loop := &f.Loops[i]; loop.Open && loop.Phase == ReviewPhaseWaitingForReviewer && !free.IsZero() {
				loop.SlotFreeSince = free
				if loop.WaitingSince.After(free) {
					loop.SlotFreeSince = loop.WaitingSince
				}
			}
		}
	}
	return nil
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
