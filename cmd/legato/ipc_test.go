package main

import (
	"os"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/server"
)

type fakeNotifier struct {
	called          bool
	workflowChanged bool
}

func (f *fakeNotifier) NotifyAgentsChanged()      { f.called = true }
func (f *fakeNotifier) NotifyAgentChanged(string) {}
func (f *fakeNotifier) NotifyWorkflowChanged(string, string) {
	f.workflowChanged = true
}
func (f *fakeNotifier) NotifyWorkflowChangedKind(string, string, string) {
	f.workflowChanged = true
}

func drainEvent(t *testing.T, ch <-chan events.Event) events.Event {
	t.Helper()
	select {
	case e := <-ch:
		return e
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for event")
	}
	panic("unreachable")
}

func TestIPCMessage_PlanExtensionProposed(t *testing.T) {
	t.Parallel()
	bus := events.New()
	ch := bus.Subscribe(events.EventPlanProposed)
	fn := &fakeNotifier{}

	msg := ipc.Message{
		Type:        "plan_extension_proposed",
		TaskID:      "parent-ext",
		PlanPath:    "/tmp/plan.yaml",
		ReplySocket: "/tmp/reply.sock",
		Mode:        "extension",
	}
	handleIPCMessage(msg, bus, fn)

	ev := drainEvent(t, ch)
	payload, ok := ev.Payload.(events.PlanProposedPayload)
	if !ok {
		t.Fatalf("expected PlanProposedPayload, got %T", ev.Payload)
	}
	if payload.ParentTaskID != "parent-ext" {
		t.Errorf("ParentTaskID = %q, want parent-ext", payload.ParentTaskID)
	}
	if payload.PlanPath != "/tmp/plan.yaml" {
		t.Errorf("PlanPath = %q, want /tmp/plan.yaml", payload.PlanPath)
	}
	if payload.ReplySocket != "/tmp/reply.sock" {
		t.Errorf("ReplySocket = %q, want /tmp/reply.sock", payload.ReplySocket)
	}
	if payload.Mode != "extension" {
		t.Errorf("Mode = %q, want extension", payload.Mode)
	}
	if fn.called {
		t.Error("NotifyAgentsChanged should not be called for plan_proposed events")
	}
}

func TestIPCMessage_PlanProposed(t *testing.T) {
	t.Parallel()
	bus := events.New()
	ch := bus.Subscribe(events.EventPlanProposed)

	msg := ipc.Message{
		Type:        "plan_proposed",
		TaskID:      "parent-1",
		PlanPath:    "/tmp/plan.yaml",
		ReplySocket: "/tmp/reply.sock",
	}
	handleIPCMessage(msg, bus, nil)

	ev := drainEvent(t, ch)
	payload, ok := ev.Payload.(events.PlanProposedPayload)
	if !ok {
		t.Fatalf("expected PlanProposedPayload, got %T", ev.Payload)
	}
	if payload.ParentTaskID != "parent-1" {
		t.Errorf("ParentTaskID = %q, want parent-1", payload.ParentTaskID)
	}
	if payload.ReplySocket != "/tmp/reply.sock" {
		t.Errorf("ReplySocket = %q, want /tmp/reply.sock", payload.ReplySocket)
	}
	if payload.Mode != "" {
		t.Errorf("Mode = %q, want empty", payload.Mode)
	}
}

func TestIPCMessage_PlanChangedPreservesPlanIdentity(t *testing.T) {
	t.Parallel()
	bus := events.New()
	ch := bus.Subscribe(events.EventPlanChanged)
	handleIPCMessage(ipc.Message{Type: "plan_changed", PlanID: "pl-task-search", TaskID: "task-1", RevisionID: "pr-1", Kind: "submitted"}, bus, nil)
	event := drainEvent(t, ch)
	payload, ok := event.Payload.(events.PlanChangedPayload)
	if !ok || payload.PlanID != "pl-task-search" || payload.TaskID != "task-1" || payload.RevisionID != "pr-1" || payload.Kind != "submitted" {
		t.Fatalf("payload = %#v", event.Payload)
	}
}

func TestIPCMessage_ReviewChangedPreservesTourIdentity(t *testing.T) {
	t.Parallel()
	bus := events.New()
	ch := bus.Subscribe(events.EventReviewChanged)

	msg := ipc.Message{
		Type:   "review_changed",
		TourID: "rt-task-1-security",
		StepID: "rs-123",
		Kind:   "answer",
	}
	handleIPCMessage(msg, bus, nil)

	ev := drainEvent(t, ch)
	payload, ok := ev.Payload.(events.ReviewChangedPayload)
	if !ok {
		t.Fatalf("expected ReviewChangedPayload, got %T", ev.Payload)
	}
	if payload.TourID != "rt-task-1-security" || payload.StepID != "rs-123" || payload.Kind != "answer" {
		t.Fatalf("payload = %+v", payload)
	}
}

func TestIPCMessage_CompletedWorkflowStepRefreshesAgents(t *testing.T) {
	t.Parallel()
	bus := events.New()
	cardUpdated := bus.Subscribe(events.EventCardUpdated)
	notifier := &fakeNotifier{}
	handleIPCMessage(ipc.Message{Type: "workflow_changed", WorkflowRunID: "wr-1", WorkflowStepID: "triage", Kind: "completed_step"}, bus, notifier)
	event := drainEvent(t, cardUpdated)
	if event.Type != events.EventCardUpdated {
		t.Fatalf("event type = %v, want EventCardUpdated", event.Type)
	}
	if payload, ok := event.Payload.(events.WorkflowChangedPayload); !ok || payload.RunID != "wr-1" {
		t.Errorf("payload = %#v, want the run: the state engine works out its card alone", event.Payload)
	}
	if !notifier.workflowChanged || !notifier.called {
		t.Fatalf("workflow changed=%v agents changed=%v", notifier.workflowChanged, notifier.called)
	}
}

func TestIPCMessage_AgentStatePublishesActivityAndCardEvents(t *testing.T) {
	t.Parallel()
	bus := events.New()
	activityChanged := bus.Subscribe(events.EventAgentActivityChanged)
	cardUpdated := bus.Subscribe(events.EventCardUpdated)
	notifier := &fakeNotifier{}

	handleIPCMessage(ipc.Message{Type: "agent_state", TaskID: "task-1", Status: "waiting"}, bus, notifier)

	activity := drainEvent(t, activityChanged)
	payload, ok := activity.Payload.(events.AgentActivityChangedPayload)
	if !ok || payload.TaskID != "task-1" || payload.Activity != "waiting" {
		t.Fatalf("activity payload = %#v", activity.Payload)
	}
	if event := drainEvent(t, cardUpdated); event.Type != events.EventCardUpdated {
		t.Fatalf("event type = %v, want EventCardUpdated", event.Type)
	}
	if !notifier.called {
		t.Fatal("NotifyAgentsChanged should be called")
	}
}

func TestIPCMessage_CardEvents(t *testing.T) {
	t.Parallel()
	for _, messageType := range []string{"task_update", "worktree_changed"} {
		t.Run(messageType, func(t *testing.T) {
			bus := events.New()
			ch := bus.Subscribe(events.EventCardUpdated)
			fn := &fakeNotifier{}

			msg := ipc.Message{Type: messageType, TaskID: "abc123"}
			handleIPCMessage(msg, bus, fn)

			ev := drainEvent(t, ch)
			if ev.Type != events.EventCardUpdated {
				t.Errorf("Type = %v, want EventCardUpdated", ev.Type)
			}
			if !fn.called {
				t.Error("NotifyAgentsChanged should be called")
			}
		})
	}
}

func TestIPCMessage_NilNotifierDoesNotPanic(t *testing.T) {
	t.Parallel()
	bus := events.New()
	ch := bus.Subscribe(events.EventCardUpdated)

	msg := ipc.Message{Type: "task_update", TaskID: "safe"}
	handleIPCMessage(msg, bus, nil)

	ev := drainEvent(t, ch)
	if ev.Type != events.EventCardUpdated {
		t.Errorf("Type = %v, want EventCardUpdated", ev.Type)
	}
}

func TestIPCMessage_AgentsChangedRefreshesNativeBindings(t *testing.T) {
	t.Parallel()
	bus := events.New()
	discovered := bus.Subscribe(events.EventAgentChimeraDiscovered)
	fn := &fakeNotifier{}

	// A Claude Code bridge binds and unbinds its agent from its own process.
	handleIPCMessage(ipc.Message{Type: "agents_changed", TaskID: "task-1"}, bus, fn)

	ev := drainEvent(t, discovered)
	payload, ok := ev.Payload.(events.AgentChimeraDiscoveredPayload)
	if !ok || payload.TaskID != "task-1" {
		t.Fatalf("payload = %#v", ev.Payload)
	}
	if !fn.called {
		t.Error("NotifyAgentsChanged should be called so web clients re-read the agent list")
	}
}

// An agent's `legato mcp serve` runs in its own process: what it shows reaches
// the running Legato as an IPC message, which must become the bus event the
// web server forwards.
func TestIPCMessage_AgentUIChangedPublishesTheItemToTheBus(t *testing.T) {
	t.Parallel()
	bus := events.New()
	ch := bus.Subscribe(events.EventAgentUIChanged)

	handleIPCMessage(ipc.Message{Type: "agent_ui_changed", TaskID: "task1", ItemID: "ui-0123456789", Placement: "inline", Revision: 3, Kind: "shown"}, bus, nil)

	payload, ok := drainEvent(t, ch).Payload.(events.AgentUIChangedPayload)
	if !ok {
		t.Fatalf("expected AgentUIChangedPayload")
	}
	if payload.TaskID != "task1" || payload.ItemID != "ui-0123456789" || payload.Placement != "inline" || payload.Revision != 3 || payload.Kind != "shown" {
		t.Fatalf("payload = %+v", payload)
	}
}

// recordingServeNotifier records what the standalone server's IPC handler asks of the
// web server.
type recordingServeNotifier struct {
	fakeNotifier
	agentChanged []string
}

func (f *recordingServeNotifier) NotifyAgentChanged(taskID string) {
	f.agentChanged = append(f.agentChanged, taskID)
}

// `legato serve` has its own, shorter list of IPC messages it acts on. What
// an agent shows must be on it, or the web UI of a standalone server never
// hears about a new artifact.
func TestServeIPCMessage_AgentUIChangedReachesTheBus(t *testing.T) {
	t.Parallel()
	bus := events.New()
	ch := bus.Subscribe(events.EventAgentUIChanged)

	handleServeIPCMessage(ipc.Message{Type: "agent_ui_changed", TaskID: "task1", ItemID: "ui-0123456789", Placement: "panel", Revision: 1, Kind: "shown"}, bus, &recordingServeNotifier{})

	payload, ok := drainEvent(t, ch).Payload.(events.AgentUIChangedPayload)
	if !ok || payload.TaskID != "task1" || payload.ItemID != "ui-0123456789" || payload.Placement != "panel" || payload.Kind != "shown" {
		t.Fatalf("payload = %+v", payload)
	}
}

func TestServeIPCMessage_KeepsItsExistingRoutes(t *testing.T) {
	t.Parallel()
	bus := events.New()
	reviews := bus.Subscribe(events.EventReviewChanged)
	notifier := &recordingServeNotifier{}

	handleServeIPCMessage(ipc.Message{Type: "task_note", TaskID: "task1"}, bus, notifier)
	handleServeIPCMessage(ipc.Message{Type: "review_changed", TourID: "rt-1", Kind: "answer"}, bus, notifier)
	handleServeIPCMessage(ipc.Message{Type: "workflow_changed", WorkflowRunID: "wr-1", Kind: "completed_step"}, bus, notifier)

	if len(notifier.agentChanged) != 1 || notifier.agentChanged[0] != "task1" {
		t.Fatalf("agent changes = %v", notifier.agentChanged)
	}
	if payload, ok := drainEvent(t, reviews).Payload.(events.ReviewChangedPayload); !ok || payload.TourID != "rt-1" {
		t.Fatalf("review payload = %+v", payload)
	}
	if !notifier.workflowChanged || !notifier.called {
		t.Fatalf("workflow change was not passed on: %+v", notifier)
	}
}

// An approval created or closed in another Legato process (a CLI command, an
// agent's `legato mcp serve`, a second runtime) reaches this one's tray and
// Attention, in the TUI and in `legato serve`.
func TestApprovalChangedReachesTheBusInBothRuntimes(t *testing.T) {
	t.Parallel()
	for name, handle := range map[string]func(ipc.Message, *events.Bus){
		"tui":   func(m ipc.Message, b *events.Bus) { handleIPCMessage(m, b, nil) },
		"serve": func(m ipc.Message, b *events.Bus) { handleServeIPCMessage(m, b, &recordingServeNotifier{}) },
	} {
		t.Run(name, func(t *testing.T) {
			bus := events.New()
			ch := bus.Subscribe(events.EventApprovalChanged)

			handle(ipc.Message{Type: "approval_changed", TaskID: "task1", ItemID: "ap-1234abcd", Kind: "created"}, bus)

			payload, ok := drainEvent(t, ch).Payload.(events.ApprovalChangedPayload)
			if !ok || payload.ApprovalID != "ap-1234abcd" || payload.TaskID != "task1" || payload.Kind != "created" {
				t.Fatalf("payload = %+v", payload)
			}
		})
	}
}

// A worker run as `legato serve` tells its mains of a handed-off agent's
// activity and card as they change: the CLI's messages must reach its bus.
func TestServeIPCMessage_AgentStateAndTaskUpdatesReachTheBus(t *testing.T) {
	t.Parallel()
	bus := events.New()
	activity := bus.Subscribe(events.EventAgentActivityChanged)
	updated := bus.Subscribe(events.EventCardUpdated)

	handleServeIPCMessage(ipc.Message{Type: "agent_state", TaskID: "task1", Status: "waiting"}, bus, &recordingServeNotifier{})
	payload, ok := drainEvent(t, activity).Payload.(events.AgentActivityChangedPayload)
	if !ok || payload.TaskID != "task1" || payload.Activity != "waiting" {
		t.Fatalf("payload = %+v", payload)
	}
	handleServeIPCMessage(ipc.Message{Type: "task_update", TaskID: "task1"}, bus, &recordingServeNotifier{})
	drainEvent(t, updated)
}

// A page_pin tool in a `legato mcp serve` with no broker changes the pool
// from its own process; the running Legato must tell the extension.
func TestIPCMessage_ScopeChangedReachesTheBusInBothRuntimes(t *testing.T) {
	t.Parallel()
	for name, handle := range map[string]func(ipc.Message, *events.Bus){
		"tui":   func(m ipc.Message, b *events.Bus) { handleIPCMessage(m, b, nil) },
		"serve": func(m ipc.Message, b *events.Bus) { handleServeIPCMessage(m, b, &recordingServeNotifier{}) },
	} {
		t.Run(name, func(t *testing.T) {
			bus := events.New()
			ch := bus.Subscribe(events.EventScopeChanged)
			handle(ipc.Message{Type: "scope_changed", Content: "http://localhost:5173"}, bus)
			if payload, ok := drainEvent(t, ch).Payload.(events.ScopeChangedPayload); !ok || payload.Origin != "http://localhost:5173" {
				t.Fatalf("payload = %+v", payload)
			}
		})
	}
}

// An agent's for_operator call reaches the TUI and `legato serve` as an IPC
// message; both must reconcile Attention on it.
func TestIPCMessage_OperatorItemsChangedReachesTheBusInEveryProcess(t *testing.T) {
	t.Parallel()
	for name, handle := range map[string]func(ipc.Message, *events.Bus){
		"tui":   func(msg ipc.Message, bus *events.Bus) { handleIPCMessage(msg, bus, nil) },
		"serve": func(msg ipc.Message, bus *events.Bus) { handleServeIPCMessage(msg, bus, &recordingServeNotifier{}) },
	} {
		bus := events.New()
		ch := bus.Subscribe(events.EventOperatorItemsChanged)
		handle(ipc.Message{Type: "operator_items_changed", TaskID: "task1", ItemID: "op-0123456789"}, bus)
		payload, ok := drainEvent(t, ch).Payload.(events.OperatorItemsChangedPayload)
		if !ok || payload.TaskID != "task1" || payload.ItemID != "op-0123456789" {
			t.Fatalf("%s: payload = %+v", name, payload)
		}
	}
}

// A step an agent completes from its pane reaches serve's advance loop as a
// completed_step workflow change: the kind is what wakes it.
func TestServeIPCMessage_CompletedStepKeepsItsKind(t *testing.T) {
	t.Parallel()
	bus := events.New()
	srv := server.NewWithSwarm(nil, nil, nil, "", nil, bus, "")
	changed := bus.Subscribe(events.EventWorkflowChanged)

	handleServeIPCMessage(ipc.Message{Type: "workflow_changed", WorkflowRunID: "wr-1", WorkflowStepID: "work", Kind: "completed_step"}, bus, srv)

	payload, ok := drainEvent(t, changed).Payload.(events.WorkflowChangedPayload)
	if !ok || payload.RunID != "wr-1" || payload.StepID != "work" || payload.Kind != "completed_step" {
		t.Fatalf("payload = %+v", payload)
	}
}

// A peer message sent from another process changes the graph of agents:
// both the TUI's web server and serve's tell their clients to read it again.
func TestIPCMessage_AgentLinksChangedRefreshesTheWebUI(t *testing.T) {
	t.Parallel()
	tui := &fakeNotifier{}
	handleIPCMessage(ipc.Message{Type: agentLinksChanged}, events.New(), tui)
	if !tui.called {
		t.Error("the TUI's web server was not told the agents changed")
	}
	serve := &fakeNotifier{}
	handleServeIPCMessage(ipc.Message{Type: agentLinksChanged}, events.New(), serve)
	if !serve.called {
		t.Error("serve's web server was not told the agents changed")
	}
}

// The TUI's web server hears a workflow change from another process once:
// on the bus, which its forwarder sends on, and the advance loop reads.
func TestIPCMessage_WorkflowChangedIsPublishedOnce(t *testing.T) {
	t.Parallel()
	bus := events.New()
	srv := server.NewWithSwarm(nil, nil, nil, "", nil, bus, "")
	srv.StartWorkflowEvents()
	changed := bus.Subscribe(events.EventWorkflowChanged)

	handleIPCMessage(ipc.Message{Type: "workflow_changed", WorkflowRunID: "wr-1", WorkflowStepID: "work", Kind: "completed_step"}, bus, srv)

	payload, ok := drainEvent(t, changed).Payload.(events.WorkflowChangedPayload)
	if !ok || payload.RunID != "wr-1" || payload.Kind != "completed_step" {
		t.Fatalf("payload = %+v", payload)
	}
	select {
	case event := <-changed:
		t.Fatalf("published twice: %+v", event.Payload)
	case <-time.After(100 * time.Millisecond):
	}
}

// A step's agent going idle shows on its run's page in the TUI's web server
// as it does in serve's.
func TestIPCMessage_AgentStateTellsTheRunPage(t *testing.T) {
	t.Parallel()
	notifier := &recordingServeNotifier{}
	handleIPCMessage(ipc.Message{Type: "agent_state", TaskID: "task-1", Status: "idle"}, events.New(), notifier)
	if len(notifier.agentChanged) != 1 || notifier.agentChanged[0] != "task-1" {
		t.Fatalf("agent changed = %v", notifier.agentChanged)
	}
}

// What the TUI's workflow service changes reaches a `legato serve` on the
// same database, and the TUI does not act on its own message again.
func TestTheTUIsWorkflowChangesReachOtherProcesses(t *testing.T) {
	t.Parallel()
	var sent []ipc.Message
	listener := workflowChangeBroadcaster(func(msg ipc.Message) { sent = append(sent, msg) })
	listener(events.WorkflowChangedPayload{RunID: "wr-1", StepID: "work", Kind: "step_started"})
	if len(sent) != 1 || sent[0].Type != "workflow_changed" || sent[0].WorkflowRunID != "wr-1" || sent[0].WorkflowStepID != "work" || sent[0].Kind != "step_started" || sent[0].PID != os.Getpid() {
		t.Fatalf("sent = %+v", sent)
	}

	bus := events.New()
	changed := bus.Subscribe(events.EventWorkflowChanged)
	notifier := &fakeNotifier{}
	handleIPCMessage(sent[0], bus, notifier)
	if notifier.workflowChanged {
		t.Fatal("the TUI told its web UI of its own change again")
	}
	select {
	case event := <-changed:
		t.Fatalf("the TUI published its own change again: %+v", event.Payload)
	case <-time.After(100 * time.Millisecond):
	}
}

// A managed hook run recorded through the broker reaches every process, for
// the warnings and the web UI (LEG-699).
func TestIPCMessage_ManagedHookRunsReachTheBusInBothRuntimes(t *testing.T) {
	t.Parallel()
	for name, handle := range map[string]func(ipc.Message, *events.Bus){
		"tui":   func(msg ipc.Message, bus *events.Bus) { handleIPCMessage(msg, bus, nil) },
		"serve": func(msg ipc.Message, bus *events.Bus) { handleServeIPCMessage(msg, bus, &recordingServeNotifier{}) },
	} {
		bus := events.New()
		ch := bus.Subscribe(events.EventManagedHookRunsRecorded)
		handle(ipc.Message{Type: cli.IPCManagedHookRuns, TaskID: "task1", Content: "ex-1"}, bus)
		payload, ok := drainEvent(t, ch).Payload.(events.ManagedHookRunsRecordedPayload)
		if !ok || payload.TaskID != "task1" || payload.ExecutionID != "ex-1" {
			t.Fatalf("%s: payload = %+v", name, payload)
		}
	}
}

// A card linked to a pull request by another process reaches serve's bus:
// its links and state are worked out again, not left to the sweep.
func TestServeHearsOfAPullRequestLinkedElsewhere(t *testing.T) {
	t.Parallel()
	bus := events.New()
	ch := bus.Subscribe(events.EventPRStatusUpdated)
	handleServeIPCMessage(ipc.Message{Type: "pr_linked", TaskID: "task1"}, bus, &recordingServeNotifier{})
	if p, ok := drainEvent(t, ch).Payload.(events.PRStatusUpdatedPayload); !ok || len(p.TaskIDs) != 1 || p.TaskIDs[0] != "task1" {
		t.Errorf("payload %+v", p)
	}
}

// A swarm's changes and a conductor's plan, sent by the swarm CLI, reach
// the web UI of a standalone `legato serve` as they do the TUI's (LEG-780:
// serve's list left them out, so its web UI heard of them only on reload).
func TestIPCMessage_SwarmChangesAndPlansReachTheBusInBothRuntimes(t *testing.T) {
	t.Parallel()
	for name, handle := range map[string]func(ipc.Message, *events.Bus){
		"tui":   func(m ipc.Message, b *events.Bus) { handleIPCMessage(m, b, nil) },
		"serve": func(m ipc.Message, b *events.Bus) { handleServeIPCMessage(m, b, &recordingServeNotifier{}) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			bus := events.New()
			swarms := bus.Subscribe(events.EventSwarmChanged)
			plans := bus.Subscribe(events.EventPlanProposed)
			handle(ipc.Message{Type: "swarm_changed", TaskID: "parent", Status: "st-1", Content: "built"}, bus)
			if payload, ok := drainEvent(t, swarms).Payload.(events.SwarmChangedPayload); !ok || payload.ParentTaskID != "parent" || payload.NewStatus != "built" {
				t.Fatalf("swarm payload = %+v", payload)
			}
			handle(ipc.Message{Type: "plan_proposed", TaskID: "parent", PlanPath: "/tmp/plan.json"}, bus)
			if payload, ok := drainEvent(t, plans).Payload.(events.PlanProposedPayload); !ok || payload.ParentTaskID != "parent" || payload.PlanPath != "/tmp/plan.json" {
				t.Fatalf("plan payload = %+v", payload)
			}
		})
	}
}

// A page an agent wrote reaches this process's bus for its task, in the TUI
// and in serve alike, where the web server tells the task's page.
func TestIPCMessage_KnowledgeChangedNamesTheTask(t *testing.T) {
	t.Parallel()
	for name, handle := range map[string]func(ipc.Message, *events.Bus){
		"tui":   func(msg ipc.Message, bus *events.Bus) { handleIPCMessage(msg, bus, nil) },
		"serve": func(msg ipc.Message, bus *events.Bus) { handleServeIPCMessage(msg, bus, &recordingServeNotifier{}) },
	} {
		t.Run(name, func(t *testing.T) {
			bus := events.New()
			ch := bus.Subscribe(events.EventKnowledgeChanged)
			handle(ipc.Message{Type: cli.IPCKnowledgeChanged, TaskID: "task-1"}, bus)
			event := drainEvent(t, ch)
			if payload, ok := event.Payload.(events.KnowledgeChangedPayload); !ok || payload.TaskID != "task-1" {
				t.Fatalf("payload = %#v", event.Payload)
			}
		})
	}
}

// A knowledge room another process changed wakes this process's room
// sockets, in the TUI and in serve alike; this process's own change is on
// its bus already.
func TestIPCMessage_KnowledgeRoomChangedNamesTheRoom(t *testing.T) {
	t.Parallel()
	for name, handle := range map[string]func(ipc.Message, *events.Bus){
		"tui":   func(msg ipc.Message, bus *events.Bus) { handleIPCMessage(msg, bus, nil) },
		"serve": func(msg ipc.Message, bus *events.Bus) { handleServeIPCMessage(msg, bus, &recordingServeNotifier{}) },
	} {
		t.Run(name, func(t *testing.T) {
			bus := events.New()
			ch := bus.Subscribe(events.EventKnowledgeRoomChanged)
			handle(ipc.Message{Type: ipcKnowledgeRoomChanged, Content: "kr-own", PID: os.Getpid()}, bus)
			handle(ipc.Message{Type: ipcKnowledgeRoomChanged, Content: "kr-1", PID: os.Getpid() + 1}, bus)
			event := drainEvent(t, ch)
			if payload, ok := event.Payload.(events.KnowledgeRoomChangedPayload); !ok || payload.RoomID != "kr-1" {
				t.Fatalf("payload = %#v", event.Payload)
			}
		})
	}
}
