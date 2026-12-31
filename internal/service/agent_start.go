package service

import "log"

// StartKind is what started an agent: one kind for each way Legato starts
// agents. Every start goes through agentService.SpawnAgent, which records
// the kind on the execution, so starts can be counted and an agent list can
// say what started an agent. It never refuses or delays one: a start whose
// caller names no kind is recorded as StartUnknown.
type StartKind string

const (
	// The operator's starts.
	StartBoard     StartKind = "board"     // a card's agent, through the API (POST /api/tasks/{id}/agent)
	StartEphemeral StartKind = "ephemeral" // an agent with no card, through the API (POST /api/agents/spawn)
	StartTUI       StartKind = "tui"       // the TUI's spawn overlay, with or without a card
	StartMacro     StartKind = "macro"     // a macro started on a card

	// What Legato starts by itself.
	StartDelegation StartKind = "delegation" // an integration's delegation, resumed or new
	StartWorkflow   StartKind = "workflow"   // a workflow's agent step
	StartHandoff    StartKind = "handoff"    // a main's handoff, accepted or by its workflow
	StartReview     StartKind = "review"     // a review pass's reviewer
	StartBrief      StartKind = "brief"      // a review brief's briefer
	StartSwarm      StartKind = "swarm"      // a swarm's conductor or worker
	StartReeve      StartKind = "reeve"      // the Reeve, launched or woken

	// Agents brought back.
	StartRestart           StartKind = "restart"        // a running agent started again (Reload)
	StartSandboxSwitch     StartKind = "sandbox_switch" // a running agent moved in or out of the sandbox
	StartInterrupted       StartKind = "interrupted"    // an agent Legato's restart or a crash interrupted
	StartAuthorResume      StartKind = "author_resume"  // a review loop's author, resumed for its feedback
	StartRestore           StartKind = "restore"        // an earlier conversation, restored
	StartFreshConversation StartKind = "fresh"          // a new conversation from an earlier run's handover
	StartSwitched          StartKind = "switched"       // a step's replacement agent, switched mid-step (LEG-1134)

	// StartUnknown is a start whose caller named no kind.
	StartUnknown StartKind = "unknown"
)

// startKinds are the kinds a caller may name.
var startKinds = map[StartKind]bool{
	StartBoard: true, StartEphemeral: true, StartTUI: true, StartMacro: true,
	StartDelegation: true, StartWorkflow: true, StartHandoff: true, StartReview: true,
	StartBrief: true, StartSwarm: true, StartReeve: true,
	StartRestart: true, StartSandboxSwitch: true, StartInterrupted: true,
	StartAuthorResume: true, StartRestore: true, StartFreshConversation: true,
	StartSwitched: true,
}

// recordedStart is the kind a start is recorded and counted under.
func recordedStart(taskID string, kind StartKind) StartKind {
	if startKinds[kind] {
		return kind
	}
	log.Printf("agent %s: started with no known start kind (%q); counted as %s", taskID, kind, StartUnknown)
	return StartUnknown
}
