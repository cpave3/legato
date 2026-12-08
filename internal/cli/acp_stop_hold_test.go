package cli_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/cpave3/legato/internal/cli"
)

// The stop hold of an agent tool whose bridge runs its managed stop hooks
// itself (an ACP agent, LEG-979): the bridge reports its activity as
// legacy state, holds the stop with agent.stop_hold before its runner
// runs, and reports the runs with agent.managed_hooks. The same pairing as
// Claude Code's state hook and runner decides.

// acp reports what an ACP bridge says of its agent.
func (a *holdAgent) acp(activity string) {
	a.t.Helper()
	if _, err := call(a.h, a.token, "agent.state", map[string]any{"activity": activity}); err != nil {
		a.t.Fatalf("agent.state %q: %v", activity, err)
	}
}

// acpStop is the bridge holding its nth stop, then its runner's report.
func (a *holdAgent) acpStop(n int, outcome string) {
	a.t.Helper()
	payload := acpStopPayload(n)
	if _, err := call(a.h, a.token, cli.StopHoldOp, map[string]any{"stop_id": cli.ManagedHookStopID([]byte(payload))}); err != nil {
		a.t.Fatalf("%s: %v", cli.StopHoldOp, err)
	}
	if outcome != "" {
		a.runner(payload, outcome)
	}
}

func acpStopPayload(n int) string {
	return fmt.Sprintf(`{"hook_event_name":"Stop","session_id":"acp-1","cwd":"/work","stop_seq":%d}`, n)
}

func TestAnACPAgentsStopIsHeldUntilItsGatePasses(t *testing.T) {
	t.Parallel()
	a := newHoldAgent(t, "codeeval")
	a.acp("working")
	a.want("turn", holdState{activity: "working"})

	a.acpStop(1, "")
	a.want("gate running", holdState{activity: "working", gate: "checking codeeval"})
	a.runner(acpStopPayload(1), cli.ManagedHookBlock)
	a.want("blocked", holdState{activity: "working"})

	a.acpStop(2, "")
	a.want("second gate", holdState{activity: "working", gate: "checking codeeval"})
	a.runner(acpStopPayload(2), cli.ManagedHookPass)
	a.want("passed", holdState{activity: "idle", notified: 1})
	session, err := a.s.GetAgentSessionByTaskID(context.Background(), "abc123")
	if err != nil {
		t.Fatal(err)
	}
	if session.TurnEndedAt == "" {
		t.Error("the passed stop did not keep when the turn ended")
	}

	// The bridge's own idle report, which follows, tells nobody again.
	a.acp("")
	a.want("bridge idle", holdState{activity: "idle", notified: 1})
}

func TestAnACPStopHoldIsRefusedWithoutAStopID(t *testing.T) {
	t.Parallel()
	a := newHoldAgent(t, "codeeval")
	if _, err := call(a.h, a.token, cli.StopHoldOp, map[string]any{}); code(err) != "bad_request" {
		t.Fatalf("no stop_id: %v", err)
	}
	if _, err := call(a.h, a.token, cli.StopHoldOp, map[string]any{"stop_id": "x", "execution_id": "ex-other"}); code(err) != "forbidden" {
		t.Fatalf("another execution: %v", err)
	}
}

func TestAnACPStopWithoutStopHooksIsNotHeld(t *testing.T) {
	t.Parallel()
	a := newHoldAgent(t)
	a.acp("working")
	a.acpStop(1, "")
	a.want("no stop hooks", holdState{activity: "working"})
}

func TestAnACPAgentsCompletedStepIsHeldUntilItsGatedTurnEnds(t *testing.T) {
	t.Parallel()
	r := newHeldRunStarted(t, heldWorkflow, func(a *holdAgent) { a.acp("working") }, "codeeval")
	r.write("first")
	r.complete("41")
	r.wantSteps("completed, turn still going", "waiting_agent", "pending")

	r.acpStop(1, cli.ManagedHookBlock)
	r.wantSteps("blocked", "waiting_agent", "pending")
	r.write("fixed")
	r.acpStop(2, "")
	r.wantSteps("second gate running", "waiting_agent", "pending")
	r.runner(acpStopPayload(2), cli.ManagedHookPass)
	view := r.wantSteps("passed", "succeeded", "waiting_manual")
	if pr, report := r.outputs(view); pr != 41 || report != "fixed" {
		t.Fatalf("outputs = %v, %q", pr, report)
	}
}

// A bridge whose runner's report never came: its own idle report then
// ends the turn, and the held step goes on.
func TestAnACPAgentsHeldStepGoesOnWhenItsBridgeSettlesIt(t *testing.T) {
	t.Parallel()
	r := newHeldRunStarted(t, heldWorkflow, func(a *holdAgent) { a.acp("working") }, "codeeval")
	r.write("done")
	r.complete("7")
	r.acp("")
	r.wantSteps("bridge idle", "succeeded", "waiting_manual")
}
