package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/cpave3/legato/internal/engine/store"
)

// What a main keeps of the state a worker sends: one it knows, of a bounded
// size and the lane of the state.
func TestAWorkersStateIsKeptWithinBounds(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 30, 6, 0, 0, 0, time.UTC)
	long := strings.Repeat("\u00e9", 10_000)
	sent := &WorkerWork{WorkState: WorkState{State: WorkNeedsDecision, Lane: WorkLaneDone, Reason: long, Rule: long, Pass: -3, LastProgressAt: now,
		Decision: &WorkDecision{ID: "plan:" + long, Kind: WorkDecidePlan, Verb: long, Target: "/" + long, Reason: long, ClearedWhen: workClearedVerdict,
			Choices: []WorkAction{{ID: long}}}}, Behind: []string{"github", long, "github", "agents"}, AsOf: now}
	for range 500 {
		sent.Conditions = append(sent.Conditions, WorkCondition{Predicate: long, Target: long, Source: long, Reason: long})
	}
	// Beside it, only what this Legato could have made, at an address.
	for _, target := range []string{"/plans/p", "javascript:alert(1)", "//elsewhere", "/\\elsewhere", "http://elsewhere", "https://github.com/a/b/pull/1"} {
		sent.Also = append(sent.Also, WorkDecision{ID: "plan:p", Kind: WorkDecidePlan, Verb: "Open plan", Target: target, ClearedWhen: workClearedVerdict})
	}
	sent.Also = append(sent.Also, WorkDecision{ID: "plan:p", Kind: WorkDecidePlan, Verb: "Open plan", Target: "/plans/p", ClearedWhen: "dismissed"})
	got := keptWork(sent)
	if len(got.Also) != 2 || got.Also[0].Target != "/plans/p" || got.Also[1].Target != "https://github.com/a/b/pull/1" || got.Decision == nil || got.Decision.Choices != nil {
		t.Fatalf("kept %+v beside %+v", got.Also, got.Decision)
	}
	if got.State != WorkNeedsDecision || got.Lane != WorkLaneNeedsYou || got.Pass != 0 || len(got.Conditions) != 20 || strings.Join(got.Behind, ",") != "github,agents" {
		t.Errorf("kept %+v", got)
	}
	for _, text := range []string{got.Reason, got.Rule, got.Conditions[0].Predicate, got.Conditions[19].Reason, got.Decision.ID, got.Decision.Verb, got.Decision.Reason, got.Decision.Target} {
		if len(text) == 0 || len(text) > 500 || !utf8.ValidString(text) {
			t.Errorf("a text of %d bytes, valid %v", len(text), utf8.ValidString(text))
		}
	}
	if len(sent.Conditions) != 500 {
		t.Error("the row sent was changed")
	}
	// An honest one is kept whole.
	honest := &WorkerWork{WorkState: WorkState{State: WorkBuilding, Lane: WorkLaneMoving, Reason: "The agent is working", Rule: WorkRuleAgentRunning, LastProgressAt: now, Conditions: []WorkCondition{}}, AsOf: now}
	want, _ := json.Marshal(honest)
	if kept, _ := json.Marshal(keptWork(honest)); string(kept) != string(want) {
		t.Errorf("kept %s, want %s", kept, want)
	}
	if keptWork(&WorkerWork{WorkState: WorkState{State: "shipping"}}) != nil || keptWork(nil) != nil {
		t.Error("a state this Legato does not know was kept")
	}
}

// awayFixture is an engine whose card is away on a worker, whose rows arrive.
func newAwayFixture(t *testing.T) (f *engineFixture, says func(state string)) {
	t.Helper()
	f = newEngineFixture(t)
	f.task("card")
	f.exec(`INSERT INTO workers (instance_id, address, name, main_name, token_secret, paired_at, last_pull_at) VALUES ('w-1', 'https://box', 'box', 'desk', 's', ?, ?)`,
		f.now.Format(time.RFC3339), f.now.Format(time.RFC3339))
	f.exec(`INSERT INTO away_tasks (handoff_id, task_id, worker_instance_id, state, purpose, kind, repo, branch, left_column, created_at, updated_at)
		VALUES ('h-1', 'card', 'w-1', 'away', 'make_change', 'new_branch', 'acme/widget', 'b', 'Doing', ?, ?)`, f.now.Format(time.RFC3339), f.now.Format(time.RFC3339))
	connections := NewWorkerConnections(f.db, WorkerConnectionsOptions{Now: func() time.Time { return f.now }})
	says = func(state string) {
		t.Helper()
		row := HandoffSummary{HandoffID: "h-1", State: store.HandoffInProgress, Activity: HandoffActivityWorking,
			Work: &WorkerWork{WorkState: WorkState{State: state, Rule: "r", Reason: "now " + state, Lane: "nowhere"}, AsOf: f.now}}
		connections.applyRow(context.Background(), Worker{InstanceID: "w-1", Name: "box"}, row)
		f.ok(f.engine.Recompute(context.Background(), []string{"card"}, "card updated"))
	}
	return f, says
}

// A worker's row is kept as it is allowed to be.
func TestAWorkersRowIsKeptWithinBounds(t *testing.T) {
	t.Parallel()
	f, says := newAwayFixture(t)
	says(strings.Repeat("x", 1<<20))
	if item := f.wantState("card", WorkBuilding); item.Rule != WorkRuleAway {
		t.Errorf("item %+v, want the worker's summary", item)
	}
	row, err := f.db.GetAwayTask(context.Background(), "h-1")
	f.ok(err)
	if len(*row.LastSummary) > 1000 {
		t.Errorf("kept a summary of %d bytes", len(*row.LastSummary))
	}
	says(WorkLanding)
	if item := f.wantState("card", WorkLanding); item.Lane != WorkLaneMoving || item.Reason != "now landing" {
		t.Errorf("item %+v", item)
	}
}

// What a worker settled on is logged by the sweep after its minute, when
// its heartbeats keep everything else as it was.
func TestAWorkersSettledStateIsLoggedByAQuietSweep(t *testing.T) {
	t.Parallel()
	f, says := newAwayFixture(t)
	heartbeat := func() { f.exec(`UPDATE workers SET last_pull_at = ?`, f.now.Format(time.RFC3339)) }
	says(WorkBuilding)
	f.now = f.now.Add(10 * time.Second)
	says(WorkNeedsDecision)
	f.now = f.now.Add(time.Minute)
	heartbeat()
	before, err := f.db.WorkRevision(context.Background())
	f.ok(err)
	f.ok(f.engine.Sweep(context.Background(), workCauseSweep))
	log, err := f.engine.History(context.Background(), "card", 10)
	f.ok(err)
	if len(log) != 2 || log[0].ToState != WorkNeedsDecision {
		t.Errorf("log %+v, want building, then needs_decision", log)
	}
	if after, _ := f.db.WorkRevision(context.Background()); after != before {
		t.Errorf("revision %d after a log of an item that did not change, want %d", after, before)
	}
}

// A worker that changes its mind with every message changes the item each
// time, and the log of states once a minute: in order, and at the state it
// settled on.
func TestAFlippingWorkerIsLoggedOnceAMinute(t *testing.T) {
	t.Parallel()
	f, says := newAwayFixture(t)
	says(WorkBuilding)
	history := func() (states []string) {
		log, err := f.engine.History(context.Background(), "card", 1000)
		f.ok(err)
		from := ""
		for i := len(log) - 1; i >= 0; i-- {
			if log[i].FromState != from {
				t.Errorf("a change from %q after one to %q", log[i].FromState, from)
			}
			from = log[i].ToState
			states = append(states, from)
		}
		return states
	}
	for i := range 100 {
		f.now = f.now.Add(500 * time.Millisecond)
		says([]string{WorkNeedsDecision, WorkBuilding, WorkLanding}[i%3])
		f.wantState("card", []string{WorkNeedsDecision, WorkBuilding, WorkLanding}[i%3])
	}
	if got := history(); len(got) != 1 {
		t.Fatalf("100 changes in 50 s logged %v", got)
	}
	// The minute ends, and the sweep that follows logs where it came to: in a
	// process that took over, too.
	f.now = f.now.Add(time.Minute)
	f.engine = NewWorkEngine(f.db, f.engine.opts)
	f.ok(f.engine.Sweep(context.Background(), workCauseSweep))
	if got := history(); len(got) != 2 || got[1] != WorkNeedsDecision {
		t.Fatalf("settled: %v, want needs_decision", got)
	}
	// Home again, its own changes are logged as they come.
	f.exec(`UPDATE away_tasks SET closed_at = '2026-11-30T07:00:00Z'`)
	f.ok(f.engine.Sweep(context.Background(), workCauseSweep))
	if got := history(); len(got) != 3 || got[2] != WorkParked {
		t.Errorf("home: %v", got)
	}
}
