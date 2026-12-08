package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// Nudge and healing (LEG-741): what is done about a stall. Both read the
// item's facts first, keep the act with the stall it is about
// (work_stall_acts) and in the log of states, and then do it, so that a
// restart or a second press does nothing twice.

// WorkNudgeTag opens what a nudge tells an agent.
const WorkNudgeTag = "[legato nudge]"

var (
	// ErrNothingToNudge is an item with no stall a nudge fits now; ErrNudgeSoon
	// one nudged already, whose threshold has not passed again.
	ErrNothingToNudge = errors.New("nothing to nudge")
	ErrNudgeSoon      = errors.New("nudged already")
	// ErrNudgeNotAllowed is a caller that may not nudge.
	ErrNudgeNotAllowed = errors.New("may not nudge")
	// ErrNudgeFailed is a nudge that did not work. It counts: two that did
	// not are the operator's to decide.
	ErrNudgeFailed = errors.New("the nudge failed")
	// ErrNudgeElsewhere is one this process can't make; it does not count.
	ErrNudgeElsewhere = errors.New("this Legato process can't do that")
)

// WorkActors do what is done about a stall, by act; one missing is none this
// process can do. text is what a message says.
type WorkActors map[string]func(ctx context.Context, on WorkActOn, text string) error

func (a WorkActors) do(ctx context.Context, act string, on WorkActOn, text string) error {
	if actor := a[act]; actor != nil {
		return actor(ctx, on, text)
	}
	return ErrNudgeElsewhere
}

// SetActors gives the engine what acts on a stall. The engine that computes
// heals with it, at each sweep; any nudges.
func (e *WorkEngine) SetActors(actors WorkActors) {
	e.actorsMu.Lock()
	defer e.actorsMu.Unlock()
	e.actors = actors
}

func (e *WorkEngine) actorsNow() WorkActors {
	e.actorsMu.Lock()
	defer e.actorsMu.Unlock()
	return e.actors
}

// WorkNudged is a nudge that was made: what it did, and how many its stall
// had.
type WorkNudged struct {
	TaskID string `json:"task_id"`
	Act    string `json:"act"`
	Label  string `json:"label"`
	Nudges int    `json:"nudges"`
}

// Nudge does the one thing that fits a work item's stall, for the operator or
// the Reeve, who has one for each stall. It counts until there is progress.
func (e *WorkEngine) Nudge(ctx context.Context, by WorkCaller, taskID string) (*WorkNudged, error) {
	f, state, err := e.stalledItem(ctx, by, taskID)
	if err != nil {
		return nil, err
	}
	if err := mayNudge(f, state, by); err != nil {
		return nil, err
	}
	nudge := state.Stall.Nudge
	if err := e.actOn(ctx, stallAct{f: f, state: state, kind: store.WorkStallNudge, act: nudge.Act, label: nudge.Label, by: by.Kind, on: nudge.On}); err != nil {
		return nil, e.nudgeFailed(f.TaskID, err)
	}
	e.conditionsChanged(f.TaskID)
	return &WorkNudged{TaskID: f.TaskID, Act: nudge.Act, Label: nudge.Label, Nudges: nudge.Nudges + 1}, nil
}

// stalledItem is the item a caller names to nudge, as it stands now.
func (e *WorkEngine) stalledItem(ctx context.Context, by WorkCaller, taskID string) (*WorkFacts, *WorkState, error) {
	if by.Kind != WorkFromOperator && by.Kind != WorkFromReeve {
		return nil, nil, fmt.Errorf("%w: the operator and the Reeve nudge", ErrNudgeNotAllowed)
	}
	card, err := e.conditionCard(ctx, taskID)
	if err != nil {
		return nil, nil, err
	}
	if err := RefuseAway(ctx, e.db, card.ID); err != nil {
		return nil, nil, err
	}
	// A trial runs as real work does, with Legato's own healing and no
	// one's nudge (spec LEG-905 story 73).
	if eval, err := IsEval(ctx, e.db, card.ID); err != nil {
		return nil, nil, err
	} else if eval {
		return nil, nil, fmt.Errorf("%w: it is an eval's task, which runs without nudges", ErrNudgeNotAllowed)
	}
	f, err := e.Facts(ctx, card.ID)
	if err != nil {
		return nil, nil, err
	}
	state := Derive(*f, e.opts.Now())
	return f, &state, nil
}

// nudgeFailed is the error of a nudge that was not made, or did not work,
// which counts.
func (e *WorkEngine) nudgeFailed(taskID string, err error) error {
	switch {
	case errors.Is(err, errNudgedMeanwhile):
		return ErrNudgeSoon
	case errors.Is(err, ErrNudgeElsewhere):
		return err
	}
	e.conditionsChanged(taskID)
	return fmt.Errorf("%w: %w", ErrNudgeFailed, err)
}

// mayNudge says why an item cannot be nudged, nil when it can.
func mayNudge(f *WorkFacts, state *WorkState, by WorkCaller) error {
	switch {
	case state.Stall == nil:
		return fmt.Errorf("%w: it is not stalled (%s)", ErrNothingToNudge, words(state.State))
	case state.Stall.Healing != nil:
		return fmt.Errorf("%w: Legato heals it itself, try %d of %d", ErrNothingToNudge, state.Stall.Healing.Try, state.Stall.Healing.Of)
	case state.State != WorkStalledNudge || state.Stall.Nudge == nil:
		return fmt.Errorf("%w: it is yours to decide", ErrNothingToNudge)
	case !state.Stall.Nudge.Offered:
		return fmt.Errorf("%w: it may be again at %s", ErrNudgeSoon, state.Stall.Nudge.AgainAt.UTC().Format(time.RFC3339))
	case by.Kind == WorkFromReeve && f.reeveNudged(state.Stall):
		return fmt.Errorf("%w: the Reeve nudged this stall once already", ErrNudgeNotAllowed)
	}
	return nil
}

// reeveNudged says the Reeve nudged a stall, since its thread last made
// progress.
func (f *WorkFacts) reeveNudged(stall *WorkStall) bool {
	return slices.ContainsFunc(f.actsSince(stall.Key, stall.MovedAt), func(act WorkStallActFact) bool {
		return act.Kind == store.WorkStallNudge && act.By == WorkFromReeve
	})
}

// stallAct is something to do about an item's stall.
type stallAct struct {
	f                    *WorkFacts
	state                *WorkState
	kind, act, label, by string
	on                   WorkActOn
}

// errNudgedMeanwhile is an act another process, or press, kept first.
var errNudgedMeanwhile = errors.New("done meanwhile")

// actOn keeps an act and does it. One that fails counts; one this process
// can't do is dropped again.
func (e *WorkEngine) actOn(ctx context.Context, a stallAct) error {
	actors := e.actorsNow()
	if actors == nil {
		return ErrNudgeElsewhere
	}
	act, line := a.records(e.opts.Now())
	id, err := e.db.AddWorkStallAct(ctx, act, a.f.lastAct(act.StallKey, a.kind), line)
	if errors.Is(err, store.ErrConflict) {
		return errNudgedMeanwhile
	}
	if err != nil {
		return err
	}
	text := fmt.Sprintf("%s This work shows as stalled: %s. Go on with it now, or say what it waits for: declare it (declare_block), or ask the operator or the Reeve.", WorkNudgeTag, a.state.Reason)
	err = actors.do(ctx, a.act, a.on, text)
	if errors.Is(err, ErrNudgeElsewhere) {
		return errors.Join(err, e.db.UndoWorkStallAct(context.WithoutCancel(ctx), id, line))
	}
	if err == nil {
		log.Printf("work items: %s: %s", a.f.TaskID, line.Reason)
	}
	return err
}

// records are an act as it is kept, and what the log of states says of it.
func (a stallAct) records(now time.Time) (store.WorkStallAct, store.WorkStateChange) {
	at, verb, moved := now.UTC().Format(time.RFC3339), "Nudged", ""
	if a.kind == store.WorkStallTry {
		verb = "Tried to heal it"
	}
	if at := a.state.Stall.MovedAt; !at.IsZero() {
		moved = at.UTC().Format(time.RFC3339)
	}
	return store.WorkStallAct{TaskID: a.f.TaskID, StallKey: a.state.Stall.Key, Kind: a.kind, Act: a.act, DoneBy: a.by, Detail: a.label, MovedAt: moved, At: at},
		store.WorkStateChange{TaskID: a.f.TaskID, FromState: a.state.State, ToState: a.state.State, Reason: verb + ": " + a.label + " (" + a.state.Reason + ")", Cause: a.kind + " by " + a.by, At: at}
}

// lastAct is when something of a kind was last done about a stall, zero for
// never.
func (f *WorkFacts) lastAct(key, kind string) time.Time {
	var last time.Time
	for _, act := range f.StallActs {
		if act.Key == key && act.Kind == kind {
			last = act.At
		}
	}
	return last
}

// Heal makes the tries that are due of the items whose stalls heal, at most
// one resume of an agent in a sweep. One sweep's at a time.
func (e *WorkEngine) Heal(ctx context.Context) {
	if e.actorsNow() == nil || !e.healing.TryLock() {
		return
	}
	defer e.healing.Unlock()
	rows, err := e.db.ListWorkItems(ctx, nil)
	if err != nil {
		log.Printf("work items: healing: %v", err)
		return
	}
	rows = slices.DeleteFunc(rows, func(row store.WorkItemRow) bool { return row.State != WorkStalledHealing })
	resumed := false
	for _, row := range rows {
		did, err := e.healItem(ctx, row.TaskID, resumed)
		resumed = resumed || did == WorkActResume
		if err != nil && !errors.Is(err, errNudgedMeanwhile) {
			log.Printf("work items: %s: healing: %v", row.TaskID, err)
		}
	}
}

// healItem makes the try that is due of one item, and says which it was.
func (e *WorkEngine) healItem(ctx context.Context, taskID string, resumed bool) (string, error) {
	f, err := e.Facts(ctx, taskID)
	if err != nil {
		return "", err
	}
	now := e.opts.Now()
	state := Derive(*f, now)
	if state.State != WorkStalledHealing || !state.Stall.Healing.due(now) {
		return "", nil
	}
	heal := state.Stall.Healing
	if heal.Act == WorkActResume && resumed {
		return "", nil
	}
	return heal.Act, e.actOn(ctx, stallAct{f: f, state: &state, kind: store.WorkStallTry, act: heal.Act,
		label: fmt.Sprintf("%s, try %d of %d", words(heal.Act), heal.Try, heal.Of), by: "legato", on: heal.On})
}

// due says a try of Legato's own is: the reconciler makes its own.
func (h *WorkHealing) due(now time.Time) bool {
	return h.Act != WorkActReconcile && h.Made < workHealTries && !now.Before(h.NextAt)
}

// NudgeAuthor tells a loop's agent author text, resuming it first when it can
// be, and starts no clock of the loop's own.
func (s *ReviewPassService) NudgeAuthor(ctx context.Context, loopID, text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, loop, err := s.openByID(ctx, loopID)
	if err != nil {
		return err
	}
	if l.AuthorTaskID == "" {
		return ErrReviewAuthorNotAgent
	}
	if err := s.reachAuthor(ctx, l, loop); err != nil {
		return err
	}
	return s.opts.Agents.QueueMessage(ctx, l.AuthorTaskID, text)
}

// StartDuePass starts the pass of a loop that nothing holds back, and says
// why when it did not start.
func (s *ReviewPassService) StartDuePass(ctx context.Context, loopID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, loop, err := s.openByID(ctx, loopID)
	if err != nil {
		return err
	}
	if loop.Phase != ReviewPhaseReady && loop.Phase != ReviewPhaseWaitingForReviewer {
		return fmt.Errorf("the review's pass is not due: it is %s", words(loop.Phase))
	}
	if s.slotsFull(ctx) {
		return errors.New("every reviewer slot is taken")
	}
	loop.Phase = ReviewPhaseReady
	if err := s.ready(ctx, l, loop); err != nil {
		return err
	}
	if after, err := s.db.GetHandoffReview(ctx, l.TaskID); err != nil || after == nil || after.Phase != ReviewPhaseReviewing {
		return errors.Join(err, fmt.Errorf("the pass did not start: it waits on %s", nameOr(words(s.waitingOn(l.TaskID)), "the review")))
	}
	return nil
}

// openByID is an open loop by its ID, as the engine moves it. Call with s.mu
// held.
func (s *ReviewPassService) openByID(ctx context.Context, loopID string) (ReviewLoop, *store.HandoffReview, error) {
	rec, err := s.openLoopByID(ctx, loopID)
	if err != nil {
		return ReviewLoop{}, nil, err
	}
	l, err := s.loop(ctx, rec.HostTask)
	if err != nil {
		return ReviewLoop{}, nil, err
	}
	loop, err := s.db.GetHandoffReview(ctx, l.TaskID)
	if err == nil && loop == nil {
		err = store.ErrNotFound
	}
	return l, loop, err
}
