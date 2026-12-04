package service

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// The keys of discovery are the IDs dashboards name: those there were stay,
// and the lanes come beside them.
func TestMQTTDiscoveryKeepsItsIDs(t *testing.T) {
	t.Parallel()
	old := []string{
		"agents_running", "agents_working", "agents_waiting", "agents_idle", "agents_background", "agents_error",
		"needs_attention", "attention_items", "agent_waiting_on_you", "pending_approvals",
	}
	lanes := []string{"work_needs_you", "work_stalled", "work_blocked", "work_moving", "work_done_today"}
	p := NewMQTTPublisher(mqttTestOptions(), nil, nil, nil, events.New(), nil)
	ids := func() []string {
		var out []string
		for _, raw := range p.discovery() {
			var payload struct {
				UniqueID   string `json:"unique_id"`
				StateTopic string `json:"state_topic"`
			}
			if err := json.Unmarshal([]byte(raw), &payload); err != nil || payload.StateTopic != "legato/test/"+payload.UniqueID[len(mqttTestOptions().InstanceID)+1:]+"/state" {
				t.Errorf("%s (%v)", raw, err)
			}
			out = append(out, payload.UniqueID[len(mqttTestOptions().InstanceID)+1:])
		}
		slices.Sort(out)
		return out
	}
	want := slices.Sorted(slices.Values(old))
	if got := ids(); !slices.Equal(got, want) {
		t.Errorf("without the engine: %v", got)
	}
	p.UseWork(fixedWork{})
	if got := ids(); !slices.Equal(got, slices.Sorted(slices.Values(slices.Concat(old, lanes)))) {
		t.Errorf("with it: %v", got)
	}
}

type fixedWork struct {
	counts WorkCounts
	err    error
}

func (w fixedWork) WorkCounts(context.Context) (WorkCounts, error) { return w.counts, w.err }

// The agents are counted by their glance, the lanes by the engine.
func TestMQTTCountsGlanceAndLanes(t *testing.T) {
	t.Parallel()
	src := &mqttTestSources{agents: []AgentSession{
		{Status: "running", Activity: store.ActivityWorking},
		{Status: "running", PlanPending: true},                                // needs you: its plan
		{Status: "running", Activity: store.ActivityWorking, OpenItems: 1},    // needs you: its question
		{Status: "running", ReeveWait: ReeveWaitOpen},                         // working, on the Reeve's answer
		{Status: "running", ReeveWait: ReeveWaitUnanswered},                   // your turn: the Reeve's to answer (LEG-787)
		{Status: "running", OpenItems: 1, OpenDoneItems: 1},                   // your turn: a done note
		{Status: "running", Stage: store.WorkStageFinished},                   // finished
		{Status: "running", Activity: store.ActivityBackground},               //
		{Status: "running", Activity: store.ActivityError, PlanPending: true}, //
	}}
	p := NewMQTTPublisher(mqttTestOptions(), src, src, mqttTestApprovals{src}, events.New(), nil)
	p.UseWork(fixedWork{counts: WorkCounts{Lanes: map[string]int{WorkLaneNeedsYou: 4, WorkLaneStalled: 2, WorkLaneBlocked: 3, WorkLaneMoving: 1}}})
	got, err := p.snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{
		"agents_running": "9", "agents_working": "2", "agents_waiting": "2", "agents_idle": "3", "agents_background": "1", "agents_error": "1", "agent_waiting_on_you": "ON",
		"work_needs_you": "4", "work_stalled": "2", "work_blocked": "3", "work_moving": "1", "work_done_today": "0",
	} {
		if got["legato/test/"+key+"/state"] != want {
			t.Errorf("%s = %s, want %s", key, got["legato/test/"+key+"/state"], want)
		}
	}
	// An engine that cannot be read is a snapshot that cannot be taken.
	p.UseWork(fixedWork{err: errors.New("locked")})
	if _, err := p.snapshot(context.Background()); err == nil {
		t.Error("a snapshot without the lanes")
	}
}
