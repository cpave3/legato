package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// Park (LEG-742): the one way out of Needs you besides a decision's own. It
// stops everything of a work item that runs and closes what it asks, by the
// paths each has, and leaves the card where it is. What it stops is listed
// first, and is confirmed as listed: of anything else it stops nothing.

// What park does, by what it is on (WorkActors).
const (
	WorkActCancelRun     = "cancel_run"
	WorkActEndLoop       = "end_loop"
	WorkActStopAgent     = "stop_agent"
	WorkActCloseApproval = "close_approval"
	WorkActCloseItem     = "close_item"
	WorkActRejectPlan    = "reject_plan"
	WorkActCloseBrief    = "close_brief"
)

const maxParkReason = 500

var (
	// ErrParkInvalid is a park without a reason; ErrParkChanged one confirmed
	// as it no longer is.
	ErrParkInvalid = errors.New("park needs a reason")
	ErrParkChanged = errors.New("what parking stops has changed")
	// ErrParkNotAllowed is a caller that may not park, ErrParkFailed a park
	// that could not stop all it listed.
	ErrParkNotAllowed = errors.New("may not park")
	ErrParkFailed     = errors.New("not everything was stopped")
)

// WorkParkStop is something that park stops or closes.
type WorkParkStop struct {
	Act   string `json:"act"`
	ID    string `json:"id"`
	Label string `json:"label"`

	on WorkActOn
}

// WorkPark is a work item to park: what that stops, and the word that
// confirms it as listed. Parked says it was.
type WorkPark struct {
	TaskID  string         `json:"task_id"`
	Key     string         `json:"key"`
	Reason  string         `json:"reason"`
	Stops   []WorkParkStop `json:"stops"`
	Confirm string         `json:"confirm"`
	Parked  bool           `json:"parked"`
}

// Park lists what parking a work item stops; with confirm, the word that came
// with that list, it stops it and keeps the item parked. The operator's alone.
func (e *WorkEngine) Park(ctx context.Context, by WorkCaller, taskID, reason, confirm string) (*WorkPark, error) {
	if by.Kind != WorkFromOperator {
		return nil, fmt.Errorf("%w: the operator parks", ErrParkNotAllowed)
	}
	reason = strings.TrimSpace(plainText(reason))
	if reason == "" || len(reason) > maxParkReason {
		return nil, fmt.Errorf("%w: one line of at most %d bytes", ErrParkInvalid, maxParkReason)
	}
	f, err := e.parkable(ctx, taskID)
	if err != nil {
		return nil, err
	}
	stops, err := e.parkStops(ctx, f)
	if err != nil {
		return nil, err
	}
	park := &WorkPark{TaskID: f.TaskID, Key: f.Card.Key, Reason: reason, Stops: stops, Confirm: confirmsStops(f.TaskID, stops)}
	switch confirm {
	case "":
		return park, nil
	case park.Confirm:
		return park, e.park(ctx, f, by, park)
	}
	return nil, ErrParkChanged
}

// parkable is the facts of an item that can be parked here: not one that is
// another instance's.
func (e *WorkEngine) parkable(ctx context.Context, taskID string) (*WorkFacts, error) {
	card, err := e.conditionCard(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if err := RefuseAway(ctx, e.db, card.ID); err != nil {
		return nil, err
	}
	f, err := e.Facts(ctx, card.ID)
	if err != nil {
		return nil, err
	}
	if f.Handoff != nil {
		return nil, fmt.Errorf("%w: it was handed off by %s, which takes it back", ErrParkNotAllowed, nameOr(f.Handoff.Main, "its main"))
	}
	return f, nil
}

// parkStops are what parking an item stops, in the order that it does: the
// runs, with the runs they started, then the loops, the agents and what they
// ask.
func (e *WorkEngine) parkStops(ctx context.Context, f *WorkFacts) ([]WorkParkStop, error) {
	stops, err := e.parkRuns(ctx, f)
	if err != nil {
		return nil, err
	}
	return append(stops, slices.Concat(f.parkWorkers(), f.parkAsks(), f.parkDocuments())...), nil
}

// parkWorkers are the item's own open loops, and its running agents.
func (f *WorkFacts) parkWorkers() []WorkParkStop {
	var stops []WorkParkStop
	for _, loop := range f.Loops {
		if loop.Open && loop.Owner == f.TaskID {
			stops = append(stops, WorkParkStop{Act: WorkActEndLoop, ID: loop.ID, Label: "End the review of " + loop.prs(), on: WorkActOn{LoopID: loop.ID}})
		}
	}
	for i := range f.Agents {
		if agent := &f.Agents[i]; agent.running() {
			stops = append(stops, WorkParkStop{Act: WorkActStopAgent, ID: agent.ExecutionID, Label: fmt.Sprintf("Stop %s (%s)", lowerFirst(agent.name()), agent.TaskID),
				on: WorkActOn{TaskID: agent.TaskID, Slot: agent.Slot, ID: agent.ExecutionID}})
		}
	}
	return stops
}

// parkAsks are the approvals and operator items that wait.
func (f *WorkFacts) parkAsks() []WorkParkStop {
	var stops []WorkParkStop
	for _, ask := range f.Asks {
		stop := WorkParkStop{Act: WorkActCloseApproval, ID: ask.ID, Label: "Close the request: " + ask.Title, on: WorkActOn{ID: ask.ID, TaskID: f.TaskID}}
		if ask.Kind == WorkAskOperatorItem {
			stop.Act, stop.Label = WorkActCloseItem, "Close the note: "+ask.Title
		}
		stops = append(stops, stop)
	}
	return stops
}

// parkDocuments are the plans and briefs that wait.
func (f *WorkFacts) parkDocuments() []WorkParkStop {
	var stops []WorkParkStop
	for _, plan := range f.Plans {
		// A design waits too, but Park rejects only plans: a design's
		// verdict is the operator's, on its canvas.
		if plan.Status == "proposed" && !plan.Design {
			stops = append(stops, WorkParkStop{Act: WorkActRejectPlan, ID: plan.ID, Label: fmt.Sprintf("Reject the plan %q", plan.Title), on: WorkActOn{ID: plan.ID, TaskID: f.TaskID}})
		}
	}
	for _, brief := range f.Briefs {
		if brief.State == BriefReady && brief.Pending > 0 && !brief.Dismissed {
			stops = append(stops, WorkParkStop{Act: WorkActCloseBrief, ID: brief.ID, Label: "Take its brief out of the review queue", on: WorkActOn{ID: brief.ID, LoopID: brief.LoopID}})
		}
	}
	return stops
}

// parkRuns are the item's live runs, parents first, and those they started
// that are live, whichever card those are of: they end with them.
func (e *WorkEngine) parkRuns(ctx context.Context, f *WorkFacts) ([]WorkParkStop, error) {
	stops := []WorkParkStop{}
	seen := map[string]bool{}
	next := []WorkParkStop{}
	for i := range f.Runs {
		if run := &f.Runs[i]; run.Live {
			next = append(next, WorkParkStop{Act: WorkActCancelRun, ID: run.ID, Label: "Cancel the run " + run.name(), on: WorkActOn{RunID: run.ID}})
		}
	}
	for ; len(next) > 0; next = next[1:] {
		run := next[0]
		if seen[run.ID] {
			continue
		}
		seen[run.ID] = true
		stops = append(stops, run)
		children, err := e.db.ListChildWorkflowRuns(ctx, run.ID)
		if err != nil {
			return nil, err
		}
		for _, child := range children {
			if runLive(child.Status) {
				next = append(next, WorkParkStop{Act: WorkActCancelRun, ID: child.ID, Label: "Cancel the run " + nameOr(child.WorkflowTitle, child.WorkflowName), on: WorkActOn{RunID: child.ID}})
			}
		}
	}
	return stops, nil
}

// prs names a loop's pull requests.
func (loop *WorkLoopFact) prs() string {
	var names []string
	for _, layer := range loop.Layers {
		names = append(names, fmt.Sprintf("#%d", layer.Number))
	}
	return nameOr(listed(names), loop.ID)
}

// confirmsStops is the word that confirms what is listed, and nothing else.
func confirmsStops(taskID string, stops []WorkParkStop) string {
	names := []string{taskID}
	for _, s := range stops {
		names = append(names, s.Act+" "+s.ID)
	}
	slices.Sort(names[1:])
	sum := sha256.Sum256([]byte(strings.Join(names, "\n")))
	return hex.EncodeToString(sum[:8])
}

// parkTakes is how long stopping what was listed may take: an older park that
// is not complete was cut short, and is none.
const parkTakes = 5 * time.Minute

// parks says a decision of an item is one that a park, done or under way,
// closes.
func (e *WorkEngine) parks(ctx context.Context, taskID, decision string) (bool, error) {
	rows, err := e.db.ListWorkParks(ctx, []string{taskID})
	if err != nil || len(rows) == 0 {
		return false, err
	}
	cut := !rows[0].Complete && e.opts.Now().Sub(storeTime(rows[0].ParkedAt)) > parkTakes
	return !cut && slices.Contains(splitList(rows[0].Decisions), decision), nil
}

// keptPark is a park as it is kept, before anything is stopped.
func (f *WorkFacts) keptPark(state WorkState, reason, by string, now time.Time) store.WorkParkRow {
	row := store.WorkParkRow{TaskID: f.TaskID, Reason: reason, ParkedBy: by, ParkedAt: now.Format(time.RFC3339Nano)}
	var prs, decisions []string
	for _, pr := range f.openPRs() {
		prs = append(prs, pr.atHead())
	}
	for _, d := range loggedDecisions(state) {
		decisions = append(decisions, d.ID)
	}
	row.PRs, row.Decisions = strings.Join(prs, ","), strings.Join(decisions, ",")
	return row
}

// park stops what was listed. That it is being parked is kept first, so that
// what is stopped leaves by it; when something could not be stopped, what was
// kept before is again.
func (e *WorkEngine) park(ctx context.Context, f *WorkFacts, by WorkCaller, park *WorkPark) error {
	defer e.conditionsChanged(f.TaskID)
	now := e.opts.Now().UTC()
	state := Derive(*f, e.opts.Now())
	before, err := e.db.ListWorkParks(ctx, []string{f.TaskID})
	if err != nil {
		return err
	}
	row := f.keptPark(state, park.Reason, by.Kind, now)
	if err := e.db.SetWorkPark(ctx, row); err != nil {
		return err
	}
	if err := e.stopListed(ctx, park); err != nil {
		return errors.Join(err, e.unpark(context.WithoutCancel(ctx), f.TaskID, before))
	}
	row.Complete, row.ParkedAt = true, e.opts.Now().UTC().Format(time.RFC3339Nano)
	if err := e.db.SetWorkPark(ctx, row); err != nil {
		return err
	}
	log.Printf("work items: %s parked: %s", f.TaskID, park.Reason)
	park.Parked = true
	_, err = e.db.ApplyWorkItems(ctx, store.WorkItemsWrite{Log: []store.WorkStateChange{{TaskID: f.TaskID, FromState: state.State, ToState: state.State,
		Reason: "Parked: " + park.Reason, Cause: "park by " + by.Kind, At: now.Format(time.RFC3339)}}})
	return err
}

// unpark keeps an item as it was kept before a park that failed.
func (e *WorkEngine) unpark(ctx context.Context, taskID string, before []store.WorkParkRow) error {
	if len(before) == 0 {
		return e.db.ClearWorkPark(ctx, taskID)
	}
	return e.db.SetWorkPark(ctx, before[0])
}

// stopListed stops what was listed, nothing of it unless this process can
// stop all of it.
func (e *WorkEngine) stopListed(ctx context.Context, park *WorkPark) error {
	actors := e.actorsNow()
	for _, s := range park.Stops {
		if actors[s.Act] == nil {
			return fmt.Errorf("%w: %s: %w", ErrParkFailed, s.Label, ErrNudgeElsewhere)
		}
	}
	for _, s := range park.Stops {
		if err := actors.do(ctx, s.Act, s.on, "parked: "+park.Reason); err != nil {
			return fmt.Errorf("%w: %s: %w", ErrParkFailed, s.Label, err)
		}
	}
	return nil
}
