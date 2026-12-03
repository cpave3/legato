package service

import (
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// A proposed design is a decision for the operator, as a proposed plan is
// (LEG-768): it opens the design's canvas, and a verdict clears it.
func TestAProposedDesignNeedsYou(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("card")
	f.session(store.Execution{ID: "ex-1", TaskID: "card", ExecutionTaskID: "card"}, store.ActivityWorking)
	at := f.now.Format(time.RFC3339)
	f.exec(`INSERT INTO designs (id, task_id, name, title, status, latest_revision, updated_at) VALUES ('dz-1', 'card', 'sidebar', 'Sidebar', 'proposed', 2, ?)`, at)
	f.sweepAll()
	item := f.item("card")
	if item.Lane != WorkLaneNeedsYou || item.Decision == nil {
		t.Fatalf("item %+v", item)
	}
	d := item.Decision
	if d.ID != "plan:design:dz-1@2" || d.Verb != "Open design" || d.Target != "/designs/dz-1" || d.Reason != `The design "Sidebar" waits for your verdict` {
		t.Fatalf("decision %+v", d)
	}

	if signal := workAttentionInput(&item, d).SignalKind; signal != AttentionSignalWorkDesign {
		t.Fatalf("signal %s", signal)
	}

	f.now = f.now.Add(5 * time.Minute)
	f.exec(`UPDATE designs SET status = 'approved', approved_at = ?`, f.now.Format("2006-01-02 15:04:05"))
	f.linked("card")
	if item := f.item("card"); item.Decision != nil && item.Decision.ID == d.ID {
		t.Fatalf("after the verdict: %+v", item.Decision)
	}
	f.wantLogged("card", "entered plan:design:dz-1@2", "decided plan:design:dz-1@2")
}

// A design a waiting gate names is that gate's decision (LEG-780): the
// operator is offered the gate alone, whose options decide both, not the
// design as well.
func TestADesignAWaitingGateNamesIsOneDecision(t *testing.T) {
	t.Parallel()
	f := newEngineFixture(t)
	f.task("card")
	at := f.now.Format(time.RFC3339)
	f.exec(`INSERT INTO designs (id, task_id, name, title, status, latest_revision, updated_at) VALUES ('dz-1', 'card', 'sidebar', 'Sidebar', 'proposed', 2, ?)`, at)
	f.run("wr-1", "card", "")
	f.stepStatus("wr-1", "work", "gate", "waiting", `{"title":"Approve the design?","design":"dz-1","options":["Approve","Revise","Stop"]}`)
	f.exec(`INSERT INTO workflow_step_attempts (id, run_id, path, step_id, attempt_number, executor_type, status, started_at) VALUES ('wa-gate', 'wr-1', 'work', 'work', 1, 'gate', 'waiting', '2026-11-30 05:30:00')`)
	f.sweepAll()
	facts := f.read("card")
	var offered []string
	for _, o := range facts.offers(f.now) {
		offered = append(offered, o.decision.ID)
	}
	if len(offered) != 1 || offered[0] != "gate:wr-1:work" {
		t.Fatalf("offered %v, want the gate alone", offered)
	}
}
