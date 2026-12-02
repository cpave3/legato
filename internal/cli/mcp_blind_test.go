package cli_test

import (
	"context"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/cli"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A blind session (LEG-762) is offered only the show tools and its stage:
// nothing that reads its task, its peers, the Reeve or the operator's MCP
// connections, whatever its options hold.
func TestABlindSessionIsOfferedOnlyTheShowToolsAndItsStage(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	execution := seedMCPAgent(t, s, "task1")
	if err := s.SetExecutionBlind(context.Background(), execution); err != nil {
		t.Fatal(err)
	}
	scope, _ := newMCPScope(t, s)
	all := cli.MCPOptions{Store: s, TaskID: "task1", ExecutionID: execution, Agents: &fakePeers{}, Credentials: &fakeCredentials{},
		CaseReplies: &fakeCaseReplies{}, Reviews: &recordingReviews{}, Scope: scope, Work: workOf(t, s)}
	names := toolNames(t, all)
	for _, tool := range strings.Split(names, ",") {
		if !strings.HasPrefix(tool, "show_") && tool != "report_stage" {
			t.Errorf("a blind session is offered %s", tool)
		}
	}
	if !strings.Contains(names, "show_artifact") || !strings.Contains(names, "report_stage") {
		t.Fatalf("tools = %s", names)
	}
	session := connectMCP(t, all)
	if result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "task_context"}); err == nil && !result.IsError {
		t.Fatalf("a blind session read its task: %q", mcpText(result))
	}
}
