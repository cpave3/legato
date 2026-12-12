// Package subagentview is a subagent as a native agent panel is shown it:
// the events that tell it of one (subagent_spawned, subagent_event,
// subagent_finished), the newest of its own events kept for a panel that
// loads later, and the status a turn's end gives it. A native bridge keeps
// one View for each subagent its agent starts.
package subagentview

import "slices"

// EventLimit bounds the events kept for each subagent: enough for a tile to
// show what it has been doing, small enough for every snapshot.
const EventLimit = 200

// The statuses of a subagent.
const (
	Running     = "running"
	Finished    = "finished"
	Interrupted = "interrupted"
	Failed      = "error"
)

// View is a subagent as a snapshot carries it: its events are the ones
// subagent_event carried, newest last, for the panel to replay.
type View struct {
	SubagentID string           `json:"subagentId"`
	Purpose    string           `json:"purpose"`
	Status     string           `json:"status"`
	Reason     string           `json:"reason,omitempty"`
	StartedAt  int64            `json:"startedAt,omitempty"`
	EndedAt    int64            `json:"endedAt,omitempty"`
	Events     []map[string]any `json:"events"`
}

// New is a subagent that has just started, at now (Unix milliseconds).
func New(id, purpose string, now int64) *View {
	return &View{SubagentID: id, Purpose: purpose, Status: Running, StartedAt: now, Events: []map[string]any{}}
}

// Running says the subagent has not ended.
func (v *View) Running() bool { return v.Status == Running }

// Spawned is the event that shows the subagent under the call that started it.
func (v *View) Spawned(parentCallID string) map[string]any {
	return map[string]any{
		"type": "subagent_spawned", "parentCallId": parentCallID,
		"subagentId": v.SubagentID, "purpose": v.Purpose, "startedAt": v.StartedAt,
	}
}

// Add keeps one of the subagent's own events, the oldest past EventLimit
// dropped, and returns it wrapped as subagent_event.
func (v *View) Add(event map[string]any) map[string]any {
	v.Events = append(v.Events, event)
	if over := len(v.Events) - EventLimit; over > 0 {
		v.Events = slices.Clone(v.Events[over:])
	}
	return map[string]any{"type": "subagent_event", "subagentId": v.SubagentID, "event": event}
}

// Finish ends the subagent as its turn ended, at now: "stop" is finished,
// "interrupted" interrupted, any other reason an error. It returns
// subagent_finished.
func (v *View) Finish(reason string, now int64) map[string]any {
	v.Reason, v.EndedAt = reason, now
	switch reason {
	case "stop":
		v.Status = Finished
	case "interrupted":
		v.Status = Interrupted
	default:
		v.Status = Failed
	}
	return map[string]any{"type": "subagent_finished", "subagentId": v.SubagentID, "reason": reason, "endedAt": now}
}

// Snapshot is a copy of the view for a snapshot, nil for no subagent.
func (v *View) Snapshot() *View {
	if v == nil {
		return nil
	}
	shown := *v
	shown.Events = slices.Clone(v.Events)
	if shown.Events == nil {
		shown.Events = []map[string]any{}
	}
	return &shown
}
