package handofftest

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/mcpserver"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A pure trial's reviewer reaches Legato only through its MCP server, as
// `legato mcp serve` gives it to Claude Code: the server built for its
// session must offer submit_review, and what it submits must land on the
// trial's run as a captured review.

// reviewerMCP serves Legato's tools to the session of an execution over a
// pair of pipes, as `legato mcp serve` serves them over stdio.
func reviewerMCP(t *testing.T, opts cli.MCPOptions) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	serverIn, clientOut := io.Pipe()
	clientIn, serverOut := io.Pipe()
	go func() { _ = mcpserver.Serve(ctx, cli.MCPServerOptions(opts), serverIn, serverOut) }()
	client := mcp.NewClient(&mcp.Implementation{Name: "claude-code", Version: "0"}, nil)
	session, err := client.Connect(ctx, &mcp.IOTransport{Reader: clientIn, Writer: clientOut}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func TestAPureTrialsClaudeCodeReviewerSubmitsThroughItsMCPServer(t *testing.T) {
	t.Parallel()
	// Claude Code reviews, as the Default usage profile has it.
	r := newReviewRun(t, ReviewPassOptions{Runtime: func(o service.ReviewPassOptions) service.ReviewPassOptions {
		o.Config, o.Advert = ReviewPassOptions{}.config, ReviewPassOptions{}.advert
		o.ReviewerDefaults = func(_ context.Context, _ string, defaults service.ReviewPassSettings) (service.ReviewPassSettings, error) {
			defaults.Agent, defaults.Model = "claude-code", ""
			return defaults, nil
		}
		return o
	}})
	r.worker.Checkout.File("a.go", 11)
	r.worker.Checkout.File("b.go", 11)
	view, _ := startPureReview(t, r, pureWorld(t))
	runID, host := view.Run.ID, view.Run.TaskID
	r.tick()
	r.tick()
	ctx := context.Background()
	card := r.cardOf(t, host)
	reviewer, err := r.worker.Store.GetAgentSessionInSlot(ctx, card, service.SlotReviewer)
	if err != nil || reviewer == nil {
		t.Fatalf("no reviewer runs: %v (run %+v)", err, r.show(t, runID).Run)
	}
	if reviewer.AgentKind != "claude-code" {
		t.Fatalf("the reviewer runs %q", reviewer.AgentKind)
	}
	if mark, err := r.worker.Store.ExecutionEvalMark(ctx, reviewer.ExecutionID); err != nil || mark != store.ExecutionEvalTrial {
		t.Fatalf("the reviewer's eval mark is %q (%v)", mark, err)
	}

	session := reviewerMCP(t, cli.MCPOptions{Store: r.worker.Store, TaskID: card, ExecutionID: reviewer.ExecutionID, Reviews: r.worker.Reviews})
	listed, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range listed.Tools {
		names = append(names, tool.Name)
	}
	if !strings.Contains(","+strings.Join(names, ",")+",", ",submit_review,") {
		t.Fatalf("the trial's reviewer is offered %v", names)
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "submit_review", Arguments: map[string]any{
		"summary": "One problem.",
		"findings": []any{map[string]any{"pr": 7, "severity": "blocking", "title": "A bug", "body": "The new line is a bug.",
			"failure_scenario": "a.go ends in bug.", "place": map[string]any{"path": "a.go", "line": 11}}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if result.IsError {
		var text strings.Builder
		for _, c := range result.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				text.WriteString(tc.Text)
			}
		}
		t.Fatalf("submit_review refused: %s", text.String())
	}
	r.worker.Settle()
	r.tick()

	effects, err := r.worker.Store.ListCapturedWorkflowStepEffects(ctx, runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range effects {
		if e.Path != "review/0/pass" || !strings.HasPrefix(e.Effect, service.ReviewEffectReview+":") {
			continue
		}
		var payload struct {
			PR       int              `json:"pr"`
			Findings []map[string]any `json:"findings"`
		}
		if err := json.Unmarshal([]byte(e.Payload), &payload); err != nil {
			t.Fatal(err)
		}
		if payload.PR == 7 && len(payload.Findings) == 1 {
			return
		}
	}
	t.Fatalf("the trial's run captured no review of #7 with the finding: %+v", effects)
}
