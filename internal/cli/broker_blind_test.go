package cli_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/cli"
)

// A blind session (LEG-762) asks the broker only what its tool and its
// workflow step need: its hooks and state, its bridge, Legato's MCP server
// (which offers it only the show tools) and `legato workflow step`. Every
// other operation, and every other command, is refused, whatever the host
// serves.
func TestTheBrokerServesABlindSessionOnlyItsToolAndItsStep(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedColumns(t, s)
	execID, token := brokerSession(t, s, "abc123")
	if err := s.SetExecutionBlind(context.Background(), execID); err != nil {
		t.Fatal(err)
	}
	served := func(context.Context, cli.BrokerCaller, json.RawMessage) (any, error) { return "served", nil }
	ran := func(context.Context, cli.BrokerCaller, json.RawMessage) (any, error) {
		return map[string]any{"exit": 0}, nil
	}
	h := cli.NewBrokerHandler(s, cli.BrokerDeps{Ops: map[string]cli.BrokerOp{
		"cli.run": ran, "mcp.list": served, "work.show": served, "review_pass.feedback": served, "credential.value": served,
	}})

	if _, err := call(h, token, "agent.state", map[string]any{"activity": "working"}); err != nil {
		t.Fatalf("its state: %v", err)
	}
	if out, err := call(h, token, "mcp.list", nil); err != nil || out != "served" {
		t.Fatalf("its MCP tools: %v %v", out, err)
	}
	for _, op := range []string{"work.show", "review_pass.feedback", "credential.value", cli.ManagedHooksOp} {
		if _, err := call(h, token, op, map[string]any{}); code(err) != "blind_session" {
			t.Errorf("%s: %v, want blind_session", op, err)
		}
	}
	for _, args := range [][]string{{"workflow", "step", "complete", "--output", "x=1"}, {"workflow", "step", "fail", "no"}} {
		if out, err := call(h, token, "cli.run", map[string]any{"args": args}); err != nil || out == nil {
			t.Errorf("legato %v: %v %v", args, out, err)
		}
	}
	for _, args := range [][]string{{"task", "show"}, {"task", "notes"}, {"workflow", "show", "wr-1"}, {"agent", "message", "x", "hi"}, {"agent", "peers"}, {"plan", "list"}} {
		if _, err := call(h, token, "cli.run", map[string]any{"args": args}); code(err) != "blind_session" {
			t.Errorf("legato %v: %v, want blind_session", args, err)
		}
	}
}

// What workflow step complete prints is the whole run, the brief and the
// rounds before among it: a blind session gets an acknowledgement instead,
// with the command's errors and exit code as they are.
func TestABlindSessionsCompletionPrintsOnlyAnAcknowledgement(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedColumns(t, s)
	execID, token := brokerSession(t, s, "abc123")
	if err := s.SetExecutionBlind(context.Background(), execID); err != nil {
		t.Fatal(err)
	}
	type runResult struct {
		Stdout []byte `json:"stdout"`
		Stderr []byte `json:"stderr"`
		Exit   int    `json:"exit"`
	}
	result := runResult{Stdout: []byte(`{"run":{"inputs_json":"SENTINEL-BRIEF"}}`), Stderr: []byte("a note"), Exit: 0}
	h := cli.NewBrokerHandler(s, cli.BrokerDeps{Ops: map[string]cli.BrokerOp{
		"cli.run": func(context.Context, cli.BrokerCaller, json.RawMessage) (any, error) { return result, nil },
	}})
	for _, verb := range []string{"complete", "fail"} {
		out, err := call(h, token, "cli.run", map[string]any{"args": []string{"workflow", "step", verb, "x"}})
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(out)
		var got runResult
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(got.Stdout), "SENTINEL") || !strings.Contains(string(got.Stdout), `"ok":true`) || string(got.Stderr) != "a note" || got.Exit != 0 {
			t.Fatalf("%s: a blind session got %+v (stdout %q)", verb, got, got.Stdout)
		}
	}
}
