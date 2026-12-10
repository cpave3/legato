package cli_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/store"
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
