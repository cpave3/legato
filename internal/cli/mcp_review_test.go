package cli_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/service"
)

type recordingReviews struct {
	taskID, executionID string
	got                 service.ReviewSubmission
	brief               service.BriefSubmission
}

func (r *recordingReviews) SubmitBrief(_ context.Context, taskID, executionID string, sub service.BriefSubmission) (service.BriefSubmitResult, error) {
	r.taskID, r.executionID, r.brief = taskID, executionID, sub
	return service.BriefSubmitResult{BriefID: "rb-1", Count: len(sub.Items), Message: "Accepted: the brief holds 1 item."}, nil
}

func (r *recordingReviews) Submit(_ context.Context, taskID, executionID string, sub service.ReviewSubmission) (service.ReviewSubmitResult, error) {
	r.taskID, r.executionID, r.got = taskID, executionID, sub
	return service.ReviewSubmitResult{Verdict: "changes", Message: "Accepted: the verdict is changes."}, nil
}

func toolNames(t *testing.T, opts cli.MCPOptions) string {
	t.Helper()
	listed, err := connectMCP(t, opts).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range listed.Tools {
		names = append(names, tool.Name)
	}
	return strings.Join(names, ",")
}

func TestSubmitReviewIsOfferedToTheReviewerOnly(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	author := seedMCPAgent(t, s, "task1")
	reviewer := seedReviewer(t, s, "task1")
	reviews := &recordingReviews{}

	if names := toolNames(t, cli.MCPOptions{Store: s, TaskID: "task1", ExecutionID: author, Reviews: reviews}); strings.Contains(names, "submit_review") {
		t.Fatalf("the author is offered submit_review: %s", names)
	}
	session := connectMCP(t, cli.MCPOptions{Store: s, TaskID: "task1", ExecutionID: reviewer, Reviews: reviews})
	result := callMCP(t, session, "submit_review", map[string]any{
		"summary":  "One bug.",
		"findings": []any{map[string]any{"pr": 7, "severity": "blocking", "title": "No bound", "body": "Retries forever.", "failure_scenario": "A login while the server is down never returns.", "place": map[string]any{"path": "login.go", "line": 20, "side": "right"}}},
		"rulings":  []any{map[string]any{"finding": "f-1", "status": "resolved", "reason": "fixed"}},
	})

	if result.IsError || !strings.Contains(mcpText(result), "verdict is changes") {
		t.Fatalf("submit_review = %q (error %v)", mcpText(result), result.IsError)
	}
	got := reviews.got
	if reviews.taskID != "task1" || reviews.executionID != reviewer || got.Summary != "One bug." || len(got.Findings) != 1 ||
		got.Findings[0].Place == nil || got.Findings[0].Place.Side != "RIGHT" || len(got.Rulings) != 1 || got.Rulings[0].Finding != "f-1" {
		t.Fatalf("submitted %+v by %s/%s", got, reviews.taskID, reviews.executionID)
	}
}

// seedBriefer is a running agent in the task's briefer slot; it returns its
// execution.
func seedBriefer(t *testing.T, s *store.Store, taskID string) string {
	t.Helper()
	ctx := context.Background()
	id, err := s.InsertAgentSessionReturningID(ctx, store.AgentSession{TaskID: taskID, Slot: service.SlotBriefer, TmuxSession: "legato-" + taskID + "_briefer", Status: "running"})
	if err != nil {
		t.Fatal(err)
	}
	execution := "exec-" + taskID + "-briefer"
	if err := s.CreateExecution(ctx, store.Execution{ID: execution, Kind: store.ExecutionInteractive, Status: store.ExecutionRunning, TaskID: taskID, ExecutionTaskID: taskID, TaskTitle: "Test", AgentSessionID: &id, StartedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	return execution
}

func TestSubmitBriefIsOfferedToTheBrieferOnly(t *testing.T) {
	s := newTestStore(t)
	author := seedMCPAgent(t, s, "task1")
	reviewer := seedReviewer(t, s, "task1")
	briefer := seedBriefer(t, s, "task1")
	reviews := &recordingReviews{}

	for name, execution := range map[string]string{"the author": author, "the reviewer": reviewer} {
		if names := toolNames(t, cli.MCPOptions{Store: s, TaskID: "task1", ExecutionID: execution, Reviews: reviews}); strings.Contains(names, "submit_brief") {
			t.Fatalf("%s is offered submit_brief: %s", name, names)
		}
	}
	if names := toolNames(t, cli.MCPOptions{Store: s, TaskID: "task1", ExecutionID: briefer, Reviews: reviews}); strings.Contains(names, "submit_review") || !strings.Contains(names, "submit_brief") {
		t.Fatalf("the briefer is offered %s", names)
	}
	session := connectMCP(t, cli.MCPOptions{Store: s, TaskID: "task1", ExecutionID: briefer, Reviews: reviews})
	result := callMCP(t, session, "submit_brief", map[string]any{
		"items": []any{map[string]any{"kind": "irreversible", "severity": "high", "title": "Migration 168", "why_human": "It cannot be undone once released.",
			"recommendation": "Ship it behind the flag.", "check": "Read the migration.", "source": map[string]any{"type": "path_rule", "ref": "migration"},
			"anchors": []any{map[string]any{"pr": 7, "path": "m.sql", "start_line": 1, "end_line": 4, "side": "right"}}}},
	})
	if result.IsError || !strings.Contains(mcpText(result), "holds 1 item") {
		t.Fatalf("submit_brief = %q (error %v)", mcpText(result), result.IsError)
	}
	got := reviews.brief
	if reviews.taskID != "task1" || reviews.executionID != briefer || len(got.Items) != 1 || got.Items[0].Source.Type != "path_rule" ||
		len(got.Items[0].Anchors) != 1 || got.Items[0].Anchors[0].Side != "RIGHT" || got.Items[0].Anchors[0].EndLine != 4 ||
		got.Items[0].Recommendation != "Ship it behind the flag." {
		t.Fatalf("submitted %+v by %s/%s", got, reviews.taskID, reviews.executionID)
	}
}
