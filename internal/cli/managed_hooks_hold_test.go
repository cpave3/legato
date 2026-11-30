package cli_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/broker"
	"github.com/cpave3/legato/internal/engine/store"
)

// The state seam of the pending-stop hold (LEG-700): Legato's state hook and
// the managed-hooks runner report the same Stop, through the real broker
// handler and SQLite, in either order; the agent stays working until the
// runner's answer settles it, with one "finished" when it really stops.

type holdAgent struct {
	t         *testing.T
	s         *store.Store
	h         broker.Handler
	token     string
	execution string
	notifier  *recordingNotifier
}

// newHoldAgent is a running Claude Code agent whose spawn gave it the stop
// hooks named (none: an agent with no managed stop hook).
func newHoldAgent(t *testing.T, stopHooks ...string) *holdAgent {
	t.Helper()
	s := newTestStore(t)
	seedColumns(t, s)
	execID, token := brokerSession(t, s, "abc123")
	ctx := context.Background()
	if err := s.UpdateTaskNotifyEnabled(ctx, "abc123", true); err != nil {
		t.Fatal(err)
	}
	hooks := []store.ExecutionManagedHook{{Name: "starter", Events: []string{"session_start"}}}
	for _, name := range stopHooks {
		hooks = append(hooks, store.ExecutionManagedHook{Name: name, Events: []string{"stop"}, StopTimeout: 120})
	}
	hooks = append(hooks, store.ExecutionManagedHook{Name: "zz-off", Events: []string{"stop"}, Off: []string{"off:global"}, StopTimeout: 600})
	if err := s.RecordExecutionManagedHooks(ctx, store.ManagedHooksOwner{ExecutionID: execID, TaskID: "abc123"}, hooks, nil); err != nil {
		t.Fatal(err)
	}
	notifier := &recordingNotifier{}
	return &holdAgent{t: t, s: s, h: cli.NewBrokerHandler(s, cli.BrokerDeps{Push: notifier}), token: token, execution: execID, notifier: notifier}
}

// stopPayload is a main-loop Stop as Claude Code sends it; n tells Stops apart.
func stopPayload(n int) string {
	return fmt.Sprintf(`{"background_tasks": [], "cwd": "/work", "hook_event_name": "Stop", "last_assistant_message": "done %d", "permission_mode": "bypassPermissions", "prompt_id": "p-%d", "session_id": "11111111-2222-3333-4444-555555555555", "stop_hook_active": %v, "transcript_path": "/home/me/.claude/projects/x/s.jsonl"}`, n, n, n > 1)
}

const holdPromptPayload = `{"cwd": "/work", "hook_event_name": "UserPromptSubmit", "prompt": "add a parser", "session_id": "11111111-2222-3333-4444-555555555555", "transcript_path": "/home/me/.claude/projects/x/s.jsonl"}`

// hook sends one of the state plugin's hooks through the broker.
func (a *holdAgent) hook(payload string) {
	a.t.Helper()
	hook, err := cli.ParseClaudeHook([]byte(payload))
	if err != nil {
		a.t.Fatal(err)
	}
	if _, err := call(a.h, a.token, "agent.hook", map[string]any{"hook": hook}); err != nil {
		a.t.Fatalf("agent.hook %s: %v", hook.Event, err)
	}
}

// hookDirect applies a state hook as `legato agent hook` does when no
// broker answers: straight to the store.
func (a *holdAgent) hookDirect(payload string) {
	a.t.Helper()
	hook, err := cli.ParseClaudeHook([]byte(payload))
	if err != nil {
		a.t.Fatal(err)
	}
	if err := cli.ApplyClaudeHook(a.s, cli.ClaudeHookReport{TaskID: "abc123", ExecutionID: a.execution, Hook: hook}, a.notifier, nil); err != nil {
		a.t.Fatal(err)
	}
}

// runner reports the stop hooks' outcome for the Stop of payload, as the
// runner does after running them.
func (a *holdAgent) runner(payload, outcome string) {
	a.t.Helper()
	stopID := cli.ManagedHookStopID([]byte(payload))
	if stopID == "" {
		a.t.Fatal("no stop_id for the payload")
	}
	report := cli.ManagedHooksReport{Event: "stop", StopID: stopID, Runs: []cli.ManagedHookRun{
		{Hook: "codeeval", Event: "stop", Outcome: outcome, StopID: stopID},
	}}
	if _, err := call(a.h, a.token, cli.ManagedHooksOp, report); err != nil {
		a.t.Fatalf("runner %s: %v", outcome, err)
	}
}

type holdState struct {
	activity, gate string
	notified       int
}

func (a *holdAgent) state() holdState {
	a.t.Helper()
	session, err := a.s.GetAgentSessionByTaskID(context.Background(), "abc123")
	if err != nil {
		a.t.Fatal(err)
	}
	activity := session.Activity
	if activity == "" {
		activity = "idle"
	}
	return holdState{activity: activity, gate: session.HookGate, notified: len(a.notifier.calls)}
}

func (a *holdAgent) want(step string, want holdState) {
	a.t.Helper()
	if got := a.state(); got != want {
		a.t.Fatalf("%s: got %+v, want %+v", step, got, want)
	}
}

func TestAHeldStopKeepsTheAgentWorkingUntilTheGatePasses(t *testing.T) {
	t.Parallel()
	a := newHoldAgent(t, "codeeval")
	a.hook(holdPromptPayload)
	a.want("prompt", holdState{activity: "working"})

	a.hook(stopPayload(1))
	a.want("first stop, gate running", holdState{activity: "working", gate: "checking codeeval"})
	a.runner(stopPayload(1), cli.ManagedHookBlock)
	a.want("blocked", holdState{activity: "working"})

	a.hook(stopPayload(2))
	a.want("second stop, gate running", holdState{activity: "working", gate: "checking codeeval"})
	a.runner(stopPayload(2), cli.ManagedHookPass)
	a.want("passed", holdState{activity: "idle", notified: 1})

	// Blocked time is working time: one span from the prompt to the stop.
	var spans []struct {
		State string  `db:"state"`
		Ended *string `db:"ended_at"`
	}
	if err := a.s.DB().Select(&spans, `SELECT state, ended_at FROM execution_activity WHERE execution_id = ? ORDER BY id`, a.execution); err != nil {
		t.Fatal(err)
	}
	if len(spans) != 1 || spans[0].State != "working" || spans[0].Ended == nil {
		t.Fatalf("activity spans = %+v, want one ended working span", spans)
	}
}

func TestAHeldStopPairsWhenTheRunnerReportsFirst(t *testing.T) {
	t.Parallel()
	for name, viaStore := range map[string]bool{"broker": false, "store": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newHoldAgent(t, "codeeval")
			send := a.hook
			if viaStore {
				send = a.hookDirect
			}
			send(holdPromptPayload)
			a.runner(stopPayload(1), cli.ManagedHookBlock)
			a.want("runner's block before the stop", holdState{activity: "working"})
			send(stopPayload(1))
			a.want("blocked stop", holdState{activity: "working"})

			a.runner(stopPayload(2), cli.ManagedHookFailed)
			send(stopPayload(2))
			a.want("failed gate settles", holdState{activity: "idle", notified: 1})
		})
	}
}

func TestAHeldStopThroughTheStoreWithoutABroker(t *testing.T) {
	t.Parallel()
	a := newHoldAgent(t, "codeeval")
	a.hookDirect(holdPromptPayload)
	a.hookDirect(stopPayload(1))
	a.want("held without a broker", holdState{activity: "working", gate: "checking codeeval"})
	a.runner(stopPayload(1), cli.ManagedHookTimeout)
	a.want("timed out gate settles", holdState{activity: "idle", notified: 1})
}

func TestACappedGateSendsOneFinishedInAll(t *testing.T) {
	t.Parallel()
	a := newHoldAgent(t, "codeeval")
	a.hook(holdPromptPayload)
	for n := 1; n <= 3; n++ {
		a.hook(stopPayload(n))
		a.runner(stopPayload(n), cli.ManagedHookBlock)
		a.want(fmt.Sprintf("block %d", n), holdState{activity: "working"})
	}
	a.hook(stopPayload(4))
	a.runner(stopPayload(4), cli.ManagedHookCapped)
	a.want("capped", holdState{activity: "idle", notified: 1})
	// A report that comes again for a settled stop changes nothing.
	a.runner(stopPayload(4), cli.ManagedHookPass)
	a.hook(stopPayload(4))
	a.want("repeated", holdState{activity: "idle", notified: 1})
}

func TestAStopWithNoManagedStopHookSettlesAsBefore(t *testing.T) {
	t.Parallel()
	a := newHoldAgent(t)
	a.hook(holdPromptPayload)
	a.hook(stopPayload(1))
	a.want("no stop hook", holdState{activity: "idle", notified: 1})
}

func TestAnAgentWithNoManagedHooksSettlesAtStopAsBefore(t *testing.T) {
	t.Parallel()
	agent := newHookAgent(t)
	if err := agent.s.UpdateTaskNotifyEnabled(context.Background(), agent.taskID, true); err != nil {
		t.Fatal(err)
	}
	for _, payload := range []string{holdPromptPayload, stopPayload(1)} {
		hook, err := cli.ParseClaudeHook([]byte(payload))
		if err != nil {
			t.Fatal(err)
		}
		if err := cli.ApplyClaudeHook(agent.s, cli.ClaudeHookReport{TaskID: agent.taskID, ExecutionID: agent.execution, Hook: hook}, agent.notifier, nil); err != nil {
			t.Fatal(err)
		}
	}
	if got := agent.now("Stop"); got.activity != "" {
		t.Fatalf("activity after stop = %q, want idle", got.activity)
	}
	if len(agent.notifier.calls) != 1 {
		t.Fatalf("notified %d times, want 1", len(agent.notifier.calls))
	}
}

func TestAStopIDIgnoresATrailingNewlineAndKeyOrder(t *testing.T) {
	t.Parallel()
	a := cli.ManagedHookStopID([]byte(stopPayload(1)))
	b := cli.ManagedHookStopID([]byte(stopPayload(1) + "\n"))
	reordered := `{"transcript_path": "/home/me/.claude/projects/x/s.jsonl", "session_id": "11111111-2222-3333-4444-555555555555", "stop_hook_active": false, "prompt_id": "p-1", "permission_mode": "bypassPermissions", "last_assistant_message": "done 1", "hook_event_name": "Stop", "cwd": "/work", "background_tasks": []}`
	c := cli.ManagedHookStopID([]byte(reordered))
	if a == "" || a != b || a != c {
		t.Fatalf("stop ids %q %q %q, want one", a, b, c)
	}
	if a == cli.ManagedHookStopID([]byte(stopPayload(2))) {
		t.Fatal("two Stops share a stop_id")
	}
	hook, err := cli.ParseClaudeHook([]byte(stopPayload(1) + "\n"))
	if err != nil || hook.StopID != a {
		t.Fatalf("ParseClaudeHook's stop_id = %q (%v), want %q", hook.StopID, err, a)
	}
	if hook, _ := cli.ParseClaudeHook([]byte(`{"hook_event_name": "Stop", "agent_id": "sub1", "session_id": "s"}`)); hook.StopID != "" {
		t.Fatalf("a subagent's Stop has stop_id %q", hook.StopID)
	}
}

// A bridge's end of turn while the gate still runs does not settle the
// agent: the gate's answer does (LEG-700).
func TestABridgesTurnEndedWaitsForAHeldStop(t *testing.T) {
	t.Parallel()
	a := newHoldAgent(t, "codeeval")
	a.hook(holdPromptPayload)
	a.hook(stopPayload(1))
	if err := cli.ApplyTurnEnded(a.s, "abc123", a.execution, "completed", a.notifier, nil); err != nil {
		t.Fatal(err)
	}
	a.want("turn ended while held", holdState{activity: "working", gate: "checking codeeval"})
	a.runner(stopPayload(1), cli.ManagedHookPass)
	a.want("passed", holdState{activity: "idle", notified: 1})
}

// A new prompt supersedes a stop still held: its late answer never settles
// the newer turn (review f-4cba7b11).
func TestALateAnswerForASupersededStopLeavesTheNewTurnWorking(t *testing.T) {
	t.Parallel()
	for _, outcome := range []string{cli.ManagedHookPass, cli.ManagedHookBlock} {
		a := newHoldAgent(t, "codeeval")
		a.hook(holdPromptPayload)
		a.hook(stopPayload(1))
		a.want("held", holdState{activity: "working", gate: "checking codeeval"})
		a.hook(holdPromptPayload)
		a.want("new turn", holdState{activity: "working"})
		a.runner(stopPayload(1), outcome)
		a.want("old stop's late "+outcome, holdState{activity: "working"})
		// The new turn's own stop is held and settled as any.
		a.hook(stopPayload(2))
		a.want("new stop held", holdState{activity: "working", gate: "checking codeeval"})
		a.runner(stopPayload(2), cli.ManagedHookPass)
		a.want("new stop passed", holdState{activity: "idle", notified: 1})
	}
}

// The backstop (LEG-701): a held stop the runner never answered settles at
// its deadline, once, and records the run as unreported.
func TestTheBackstopSettlesAStopTheRunnerNeverAnswered(t *testing.T) {
	t.Parallel()
	a := newHoldAgent(t, "codeeval")
	ctx := context.Background()
	a.hook(holdPromptPayload)
	a.hook(stopPayload(1))
	a.want("held", holdState{activity: "working", gate: "checking codeeval"})

	if n, err := cli.SweepPendingStops(ctx, a.s, time.Now(), a.notifier, nil); err != nil || n != 0 {
		t.Fatalf("a sweep before the deadline settled %d (%v)", n, err)
	}
	late := time.Now().Add(125*time.Second + time.Second)
	if n, err := cli.SweepPendingStops(ctx, a.s, late, a.notifier, nil); err != nil || n != 1 {
		t.Fatalf("the sweep after the deadline settled %d (%v), want 1", n, err)
	}
	a.want("settled by the backstop", holdState{activity: "idle", notified: 1})
	runs, err := a.s.ManagedHookRuns(ctx, a.execution, 10)
	if err != nil || len(runs) != 1 || runs[0].Outcome != "unreported" || runs[0].Hook != "codeeval" || runs[0].StopID != cli.ManagedHookStopID([]byte(stopPayload(1))) {
		t.Fatalf("runs = %+v (%v), want one unreported codeeval run", runs, err)
	}

	// The runner's late answer, and another sweep, settle nothing twice.
	a.runner(stopPayload(1), cli.ManagedHookPass)
	if n, _ := cli.SweepPendingStops(ctx, a.s, late, a.notifier, nil); n != 0 {
		t.Fatalf("a second sweep settled %d", n)
	}
	a.want("after the late answer", holdState{activity: "idle", notified: 1})
}

// The backstop never settles a stop a new prompt superseded (review
// f-4cba7b11, its backstop half).
func TestTheBackstopLeavesASupersededStopAlone(t *testing.T) {
	t.Parallel()
	a := newHoldAgent(t, "codeeval")
	a.hook(holdPromptPayload)
	a.hook(stopPayload(1))
	a.hook(holdPromptPayload)
	if n, err := cli.SweepPendingStops(context.Background(), a.s, time.Now().Add(time.Hour), a.notifier, nil); err != nil || n != 0 {
		t.Fatalf("the sweep settled %d (%v), want none", n, err)
	}
	a.want("new turn", holdState{activity: "working"})
}
