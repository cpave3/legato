package service

import (
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// When a worker's row goes, since the last one sent of its handoff.
func TestWhenASummaryRowIsDue(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 11, 30, 6, 0, 0, 0, time.UTC)
	work := func(state string, asOf time.Time) *WorkerWork {
		return &WorkerWork{WorkState: WorkState{State: state, Conditions: []WorkCondition{}}, AsOf: asOf}
	}
	last := HandoffSummary{HandoffID: "h-1", State: store.HandoffInProgress, Activity: HandoffActivityWorking, Work: work(WorkBuilding, at)}
	for _, tc := range []struct {
		name  string
		row   HandoffSummary
		since time.Duration
		due   bool
		wait  time.Duration
	}{
		{"nothing new", last, time.Hour, false, 0},
		{"the state still holds", HandoffSummary{Work: work(WorkBuilding, at.Add(30*time.Second))}, 30 * time.Second, false, 0},
		{"the state still holds, a minute on", HandoffSummary{Work: work(WorkBuilding, at.Add(time.Minute))}, time.Minute, true, 0},
		{"another state", HandoffSummary{Work: work(WorkNeedsDecision, at)}, 2 * time.Second, true, 0},
		{"another state within the second", HandoffSummary{Work: work(WorkNeedsDecision, at)}, 300 * time.Millisecond, false, 700 * time.Millisecond},
		{"no state any more", HandoffSummary{}, 2 * time.Second, true, 0},
		{"another activity within the second", HandoffSummary{Activity: HandoffActivityIdle, Work: last.Work}, 300 * time.Millisecond, false, 700 * time.Millisecond},
		{"a column and a state at once", HandoffSummary{Column: "Done", Work: work(WorkDone, at)}, 0, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			row := tc.row
			row.HandoffID, row.State = last.HandoffID, last.State
			if row.Activity == "" {
				row.Activity = last.Activity
			}
			if due, wait := handoffRowDue(last, row, tc.since); due != tc.due || wait != tc.wait {
				t.Errorf("due %v in %s, want %v in %s", due, wait, tc.due, tc.wait)
			}
		})
	}
}

// A main tells its board of a row, not of one that says only that the state
// still holds.
func TestARowThatOnlyRedatesTheStateIsNoChange(t *testing.T) {
	t.Parallel()
	kept := `{"handoff_id":"h-1","state":"in_progress","work":{"state":"building","rule":"agent_running","conditions":[],"as_of":"2026-11-30T06:00:00Z"}}`
	row := HandoffSummary{HandoffID: "h-1", State: store.HandoffInProgress,
		Work: &WorkerWork{WorkState: WorkState{State: WorkBuilding, Rule: WorkRuleAgentRunning, Conditions: []WorkCondition{}}, AsOf: time.Date(2026, 11, 30, 6, 1, 0, 0, time.UTC)}}
	if !sameAwayRow(&kept, row) {
		t.Error("a later time alone is a change")
	}
	if sameAwayRow(nil, row) {
		t.Error("the first row is no change")
	}
	row.Work.State = WorkDone
	if sameAwayRow(&kept, row) {
		t.Error("another state is no change")
	}
}
