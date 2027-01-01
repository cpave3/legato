package cli_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

func TestOnlyTheReeveIsOfferedCreateWorkspace(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	taskID, executionID := seedReeve(t, s)
	reeve := &cli.MCPReeve{ChangeSets: &fakeChangeSets{}}
	if !reeveToolNames(t, connectMCP(t, cli.MCPOptions{Store: s, TaskID: taskID, ExecutionID: executionID, Reeve: reeve}))["create_workspace"] {
		t.Fatal("the Reeve lacks create_workspace")
	}
	other := seedMCPAgent(t, s, "work-1")
	if reeveToolNames(t, connectMCP(t, cli.MCPOptions{Store: s, TaskID: "work-1", ExecutionID: other, Reeve: reeve}))["create_workspace"] {
		t.Fatal("an ordinary agent was offered create_workspace")
	}
	// Without change sets wired, the tool is not offered either.
	if reeveToolNames(t, connectMCP(t, cli.MCPOptions{Store: s, TaskID: taskID, ExecutionID: executionID, Reeve: &cli.MCPReeve{}}))["create_workspace"] {
		t.Fatal("create_workspace is offered without change sets")
	}
}

func TestCreateWorkspacePendingReturnsPendingAndProposesOnce(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	sets := &fakeChangeSets{}
	taskID, executionID := seedReeve(t, s)
	session := connectMCP(t, cli.MCPOptions{Store: s, TaskID: taskID, ExecutionID: executionID, Reeve: &cli.MCPReeve{ChangeSets: sets}})

	got := callMCP(t, session, "create_workspace", map[string]any{"name": "  Harbour  "})
	if got.IsError {
		t.Fatalf("pending is not an error: %s", mcpText(got))
	}
	text := mcpText(got)
	if !strings.Contains(text, "cs-1") || !strings.Contains(text, "ap-1") || !strings.Contains(text, "pending") || !strings.Contains(text, "not created yet") {
		t.Fatalf("pending result %q", text)
	}
	if len(sets.calls) != 1 || sets.calls[0].Method != "POST" || sets.calls[0].Path != "/api/workspaces" {
		t.Fatalf("proposed %+v", sets.calls)
	}
	var body struct {
		Name  string `json:"name"`
		Color string `json:"color"`
	}
	if err := json.Unmarshal(sets.calls[0].Body, &body); err != nil {
		t.Fatal(err)
	}
	if body.Name != "Harbour" || body.Color != service.DefaultWorkspaceColor {
		t.Fatalf("proposed body = %+v, want trimmed name and default colour", body)
	}
	// Pending means nothing is persisted yet.
	ws, _ := s.ListWorkspaces(context.Background())
	if len(ws) != 0 {
		t.Fatalf("a pending creation persisted %+v", ws)
	}
}

func TestCreateWorkspaceConfirmedReturnsPersistedIdentity(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	// The auto-run change set applies the POST before answering done,
	// so the row is present when the tool re-reads it.
	color := "#2DD4BF"
	if _, err := s.CreateWorkspace(context.Background(), store.Workspace{Name: "Harbour", Color: &color}); err != nil {
		t.Fatal(err)
	}
	sets := &fakeChangeSets{out: &service.ChangeSetOutcome{ID: "cs-9", State: "done", Level: service.LevelAuto, Report: "1 of 1 ran."}}
	taskID, executionID := seedReeve(t, s)
	session := connectMCP(t, cli.MCPOptions{Store: s, TaskID: taskID, ExecutionID: executionID, Reeve: &cli.MCPReeve{ChangeSets: sets}})

	got := callMCP(t, session, "create_workspace", map[string]any{"name": "Harbour", "color": "#2DD4BF"})
	if got.IsError {
		t.Fatalf("confirmed creation failed: %s", mcpText(got))
	}
	if text := mcpText(got); !strings.Contains(text, "Harbour") || !strings.Contains(text, "#2DD4BF") {
		t.Fatalf("confirmed result %q", text)
	}
}

func TestCreateWorkspaceExistingNameReturnsExistingWithoutProposing(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	color := "#111111"
	if _, err := s.CreateWorkspace(context.Background(), store.Workspace{Name: "Harbour", Color: &color}); err != nil {
		t.Fatal(err)
	}
	sets := &fakeChangeSets{}
	taskID, executionID := seedReeve(t, s)
	session := connectMCP(t, cli.MCPOptions{Store: s, TaskID: taskID, ExecutionID: executionID, Reeve: &cli.MCPReeve{ChangeSets: sets}})

	got := callMCP(t, session, "create_workspace", map[string]any{"name": "  HARBOUR ", "color": "#222222"})
	if got.IsError {
		t.Fatalf("existing name failed: %s", mcpText(got))
	}
	if text := mcpText(got); !strings.Contains(text, "already exists") {
		t.Fatalf("existing result %q", text)
	}
	if len(sets.calls) != 0 {
		t.Fatalf("an existing name proposed a change set: %+v", sets.calls)
	}
	ws, _ := s.ListWorkspaces(context.Background())
	if len(ws) != 1 || ws[0].Color == nil || *ws[0].Color != "#111111" {
		t.Fatalf("existing workspace was mutated: %+v", ws)
	}
}

func TestCreateWorkspaceRejectsBlankAndInvalidColour(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	sets := &fakeChangeSets{}
	taskID, executionID := seedReeve(t, s)
	session := connectMCP(t, cli.MCPOptions{Store: s, TaskID: taskID, ExecutionID: executionID, Reeve: &cli.MCPReeve{ChangeSets: sets}})

	for _, args := range []map[string]any{
		{"name": "   "},
		{"name": "Harbour", "color": "red"},
		{"name": "Harbour", "color": "#12"},
	} {
		if got := callMCP(t, session, "create_workspace", args); !got.IsError {
			t.Fatalf("%v: expected an error, got %q", args, mcpText(got))
		}
	}
	if len(sets.calls) != 0 {
		t.Fatalf("an invalid creation was proposed: %+v", sets.calls)
	}
}
