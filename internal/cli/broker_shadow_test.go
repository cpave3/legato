package cli_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/store"
)

// A shadow run's agent (LEG-921) asks the host broker only what its tool,
// its reads and its step need: its hooks and state, Legato's MCP server
// (which offers it the shadow set), credential values (which the credential
// broker lets it only read) and `legato workflow step`. Every other
// operation and command is refused without asking, and each refusal is
// audited, which is where the trace counts it.
func TestTheBrokerServesAShadowOnlyItsToolItsReadsAndItsStep(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedColumns(t, s)
	execID, token := brokerSession(t, s, "abc123")
	ctx := context.Background()
	if err := s.SetExecutionEvalMark(ctx, execID, store.ExecutionEvalShadow); err != nil {
		t.Fatal(err)
	}
	served := func(context.Context, cli.BrokerCaller, json.RawMessage) (any, error) { return "served", nil }
	h := cli.NewBrokerHandler(s, cli.BrokerDeps{Ops: map[string]cli.BrokerOp{
		"cli.run": served, "mcp.list": served, "mcp.call": served, "credential.value": served, "work.declare": served, "review_pass.feedback": served,
	}})
	if _, err := call(h, token, "agent.state", map[string]any{"activity": "working"}); err != nil {
		t.Fatalf("its state: %v", err)
	}
	for _, op := range []string{"mcp.list", "mcp.call", "credential.value"} {
		if out, err := call(h, token, op, map[string]any{}); err != nil || out != "served" {
			t.Errorf("%s: %v %v", op, out, err)
		}
	}
	for _, args := range [][]string{{"workflow", "step", "complete", "--output", "x=1"}, {"workflow", "step", "fail", "no"}} {
		if out, err := call(h, token, "cli.run", map[string]any{"args": args}); err != nil || out != "served" {
			t.Errorf("legato %v: %v %v", args, out, err)
		}
	}
	refused := 0
	for _, op := range []string{"work.declare", "review_pass.feedback", cli.ManagedHooksOp} {
		refused++
		if _, err := call(h, token, op, map[string]any{}); code(err) != "shadow_session" {
			t.Errorf("%s: %v, want shadow_session", op, err)
		}
	}
	for _, args := range [][]string{{"task", "update", "abc123", "Done"}, {"task", "note", "hi"}, {"agent", "message", "x", "hi"}, {"credential", "request", "jira"}} {
		refused++
		if _, err := call(h, token, "cli.run", map[string]any{"args": args}); code(err) != "shadow_session" {
			t.Errorf("legato %v: %v, want shadow_session", args, err)
		}
	}
	entries, err := s.ListCredentialAudit(ctx, store.CredentialAuditFilter{Event: "refuse", ExecutionID: execID})
	if err != nil || len(entries) != refused {
		t.Fatalf("audited refusals = %d (%v), want %d", len(entries), err, refused)
	}
}

// A pure trial's agent is not held to the shadow's broker: what it may ask
// beyond its reads is the eval policy layer's (LEG-928).
func TestTheBrokerServesAPureTrialsAgentAsAnyOther(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedColumns(t, s)
	execID, token := brokerSession(t, s, "abc123")
	if err := s.SetExecutionEvalMark(context.Background(), execID, store.ExecutionEvalTrial); err != nil {
		t.Fatal(err)
	}
	served := func(context.Context, cli.BrokerCaller, json.RawMessage) (any, error) { return "served", nil }
	h := cli.NewBrokerHandler(s, cli.BrokerDeps{Ops: map[string]cli.BrokerOp{"work.declare": served}})
	if out, err := call(h, token, "work.declare", map[string]any{}); err != nil || out != "served" {
		t.Fatalf("work.declare: %v %v", out, err)
	}
}
