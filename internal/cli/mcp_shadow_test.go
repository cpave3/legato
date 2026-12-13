package cli_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A shadow run's agent (LEG-921) is offered the blind set and what it needs
// to read its task and the knowledge base and say where it stands: nothing
// that writes, reaches its peers, the Reeve or the operator, whatever its
// options hold.
func TestAShadowSessionIsOfferedOnlyTheShadowSet(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	execution := seedMCPAgent(t, s, "task1")
	if err := s.SetExecutionEvalMark(context.Background(), execution, store.ExecutionEvalShadow); err != nil {
		t.Fatal(err)
	}
	scope, _ := newMCPScope(t, s)
	all := cli.MCPOptions{Store: s, TaskID: "task1", ExecutionID: execution, Agents: &fakePeers{}, Credentials: &fakeCredentials{},
		CaseReplies: &fakeCaseReplies{}, Reviews: &recordingReviews{}, Scope: scope, Work: workOf(t, s), Knowledge: configuredKnowledge{}, Rooms: idleRooms{}}
	got := strings.Split(toolNames(t, all), ",")
	want := []string{"knowledge_read", "knowledge_search", "report_stage", "session_info", "show_artifact", "show_card", "show_components", "show_studio", "show_video", "task_context"}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("a shadow session is offered %v; want %v", got, want)
	}
	session := connectMCP(t, all)
	for _, name := range []string{"add_task_note", "knowledge_create", "message_reeve", "for_operator"} {
		if result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: map[string]any{}}); err == nil && !result.IsError {
			t.Errorf("a shadow session called %s: %q", name, mcpText(result))
		}
	}
}

// A shadow reviewer (LEG-1092) is offered the shadow set and submit_review,
// which goes to the review service with its own execution (the service
// routes it to its shadow pass); a shadow in any other slot is not.
func TestAShadowReviewerIsOfferedSubmitReview(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	slot := service.ReviewShadowSlot("presets", "annotated")
	id, err := s.InsertAgentSessionReturningID(ctx, store.AgentSession{TaskID: "task1", Slot: slot, TmuxSession: service.AgentTmuxSession("task1", slot), Status: "running"})
	if err != nil {
		t.Fatal(err)
	}
	shadow := "exec-task1-shadow"
	if err := s.CreateExecution(ctx, store.Execution{ID: shadow, Kind: store.ExecutionInteractive, Status: store.ExecutionRunning, TaskID: "task1",
		ExecutionTaskID: "task1", TaskTitle: "Test", AgentSessionID: &id, StartedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	other := seedMCPAgent(t, s, "task2")
	for _, execution := range []string{shadow, other} {
		if err := s.SetExecutionEvalMark(ctx, execution, store.ExecutionEvalShadow); err != nil {
			t.Fatal(err)
		}
	}
	reviews := &recordingReviews{}
	if names := toolNames(t, cli.MCPOptions{Store: s, TaskID: "task2", ExecutionID: other, Reviews: reviews}); strings.Contains(names, "submit_review") {
		t.Fatalf("a shadow run's agent is offered submit_review: %s", names)
	}
	opts := cli.MCPOptions{Store: s, TaskID: "task1", ExecutionID: shadow, Reviews: reviews}
	if names := toolNames(t, opts); !strings.Contains(names, "submit_review") || strings.Contains(names, "add_task_note") {
		t.Fatalf("a shadow reviewer is offered %s", names)
	}
	// It runs on the real loop's card, so nothing it shows may land in that
	// card's side panel or conversation.
	if names := toolNames(t, opts); strings.Contains(names, "show_") {
		t.Fatalf("a shadow reviewer is offered a show tool: %s", names)
	}
	result := callMCP(t, connectMCP(t, opts), "submit_review", map[string]any{"summary": "Clean."})
	if result.IsError || reviews.executionID != shadow {
		t.Fatalf("submit_review = %q by %s", mcpText(result), reviews.executionID)
	}
}
