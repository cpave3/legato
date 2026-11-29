package service

import (
	"testing"
	"time"
)

func TestSummarizeRelatedAgentsGroupsByAttributionAndDetectsMixedState(t *testing.T) {
	t.Parallel()
	agents := []AgentSession{
		{TaskID: "workflow-b", AttributionTaskID: "task-a", Status: "running", Activity: "working"},
		{TaskID: "workflow-c", AttributionTaskID: "task-a", Status: "running", Activity: "waiting"},
		{TaskID: "task-b", AttributionTaskID: "task-b", Status: "running", Activity: "error"},
		{TaskID: "dead", AttributionTaskID: "task-a", Status: "dead", Activity: "error"},
	}

	summaries := SummarizeRelatedAgents(agents)
	if got := summaries["task-a"]; !got.Active || got.State != AgentActivityMixed || got.Count != 2 {
		t.Fatalf("task-a summary = %#v", got)
	}
	if got := summaries["task-b"]; !got.Active || got.State != "error" || got.Count != 1 {
		t.Fatalf("task-b summary = %#v", got)
	}
}

func TestSummarizeRelatedAgentsTreatsIdleAsAStateAndIsOrderIndependent(t *testing.T) {
	t.Parallel()
	forward := []AgentSession{
		{TaskID: "task-a", Status: "running", Activity: ""},
		{TaskID: "workflow-b", AttributionTaskID: "task-a", Status: "running", Activity: "working"},
	}
	reverse := []AgentSession{forward[1], forward[0]}

	for _, agents := range [][]AgentSession{forward, reverse} {
		got := SummarizeRelatedAgents(agents)["task-a"]
		if !got.Active || got.State != AgentActivityMixed || got.Count != 2 {
			t.Fatalf("summary = %#v", got)
		}
	}
}

func TestSummarizeRelatedAgentsPreservesSharedAndIdleStates(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		agents []AgentSession
		state  string
	}{
		{name: "shared", agents: []AgentSession{{TaskID: "a", Status: "running", Activity: "waiting"}, {TaskID: "b", AttributionTaskID: "a", Status: "running", Activity: "waiting"}}, state: "waiting"},
		{name: "idle", agents: []AgentSession{{TaskID: "a", Status: "running"}, {TaskID: "b", AttributionTaskID: "a", Status: "running"}}, state: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SummarizeRelatedAgents(tt.agents)["a"]
			if !got.Active || got.State != tt.state || got.Count != 2 {
				t.Fatalf("summary = %#v", got)
			}
		})
	}
}

func TestSummarizeRelatedAgentsNamesTheAgentToolOnlyWhenTheAgentsShareOne(t *testing.T) {
	t.Parallel()
	same := SummarizeRelatedAgents([]AgentSession{
		{TaskID: "a", AgentKind: "codex", Status: "running"},
		{TaskID: "b", AttributionTaskID: "a", AgentKind: "codex", Status: "running"},
	})["a"]
	if same.Kind != "codex" {
		t.Fatalf("shared kind = %q, want codex", same.Kind)
	}
	mixed := SummarizeRelatedAgents([]AgentSession{
		{TaskID: "a", AgentKind: "codex", Status: "running"},
		{TaskID: "b", AttributionTaskID: "a", AgentKind: "claude-code", Status: "running"},
	})["a"]
	if mixed.Kind != "" {
		t.Fatalf("mixed kind = %q, want none", mixed.Kind)
	}
}

func TestSummarizeRelatedAgentsNamesTheEngramOnlyWhenTheAgentsShareOne(t *testing.T) {
	t.Parallel()
	one := SummarizeRelatedAgents([]AgentSession{{TaskID: "t", Status: "running", AgentKind: "claude-code", Engram: "hestia"}})
	if one["t"].Engram != "hestia" {
		t.Fatalf("one agent: %+v", one["t"])
	}
	two := SummarizeRelatedAgents([]AgentSession{
		{TaskID: "t", Status: "running", Engram: "hestia"},
		{TaskID: "w", AttributionTaskID: "t", Status: "running", Engram: "argus"},
	})
	if two["t"].Engram != "" {
		t.Fatalf("two engrams: %+v", two["t"])
	}
}

func TestSummarizeRelatedAgentsKeepsTheMainAgentsOwnStateBesideAWaitingSlot(t *testing.T) {
	t.Parallel()
	summaries := SummarizeRelatedAgents([]AgentSession{
		{TaskID: "t1", Status: "running", Activity: "working"},
		{TaskID: "t1_reviewer", CardTaskID: "t1", Slot: SlotReviewer, Status: "running", Activity: "waiting"},
	})
	if got := summaries["t1"]; got.State != "waiting" || got.MainState != "working" {
		t.Fatalf("summary = %+v", got)
	}
}

// A card's agent that waits on the Reeve says so, with since when (LEG-613).
func TestACardsAgentWaitingOnTheReeveSaysSo(t *testing.T) {
	t.Parallel()
	since := time.Date(2026, 11, 24, 5, 0, 0, 0, time.UTC)
	summaries := SummarizeRelatedAgents([]AgentSession{
		{TaskID: "task-a", AttributionTaskID: "task-a", Status: "running", Stage: "implementing", ReeveWait: ReeveWaitOpen, ReeveWaitSince: &since},
		{TaskID: "task-b", AttributionTaskID: "task-b", Status: "running", Stage: "implementing"},
	})
	if got := summaries["task-a"]; got.WaitingOn != "reeve" || got.WaitingSince == nil || !got.WaitingSince.Equal(since) || got.Glance != GlanceWorking {
		t.Fatalf("task-a = %#v", got)
	}
	if got := summaries["task-b"]; got.WaitingOn != "" || got.WaitingSince != nil {
		t.Fatalf("task-b = %#v", got)
	}
}

// A card says what its working main agent's held stop waits on (LEG-703).
func TestACardSummaryNamesTheGateItsWorkingAgentWaitsOn(t *testing.T) {
	t.Parallel()
	summaries := SummarizeRelatedAgents([]AgentSession{
		{TaskID: "t1", Status: "running", Activity: "working", HookGate: "checking codeeval"},
		{TaskID: "t2", Status: "running", Activity: "", HookGate: "checking codeeval"},
		{TaskID: "t3", Status: "running", Activity: "working"},
	})
	if summaries["t1"].HookGate != "checking codeeval" || summaries["t2"].HookGate != "" || summaries["t3"].HookGate != "" {
		t.Fatalf("gates = %q %q %q", summaries["t1"].HookGate, summaries["t2"].HookGate, summaries["t3"].HookGate)
	}
}
