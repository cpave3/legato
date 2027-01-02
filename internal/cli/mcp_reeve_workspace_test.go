package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/server"
	"github.com/cpave3/legato/internal/service"
	"net/http/httptest"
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

func TestCreateWorkspaceDoneBindsToAppliedResponse(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	// The row is not seeded: the answer must come from the applied
	// response the change-set run captured, not from a name lookup.
	sets := &fakeChangeSets{out: &service.ChangeSetOutcome{
		ID: "cs-9", State: "done", Level: service.LevelAuto, Report: "1 of 1 ran.",
		Results: []service.CallResult{{Call: 1, State: "ran", Status: 201, Detail: `{"id":42,"name":"Harbour","color":"#2DD4BF"}`}},
	}}
	taskID, executionID := seedReeve(t, s)
	session := connectMCP(t, cli.MCPOptions{Store: s, TaskID: taskID, ExecutionID: executionID, Reeve: &cli.MCPReeve{ChangeSets: sets}})

	got := callMCP(t, session, "create_workspace", map[string]any{"name": "Harbour", "color": "#2DD4BF"})
	if got.IsError {
		t.Fatalf("confirmed creation failed: %s", mcpText(got))
	}
	if text := mcpText(got); !strings.Contains(text, "Harbour") || !strings.Contains(text, "id 42") || !strings.Contains(text, "#2DD4BF") {
		t.Fatalf("confirmed result %q", text)
	}
	if len(sets.calls) != 1 {
		t.Fatalf("proposed %+v", sets.calls)
	}
}

func TestCreateWorkspaceDoneWithNoAppliedResponseDoesNotClaimSuccess(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	// A rival row appears under the normalized name while the set
	// runs, and the outcome carries no applied response: the tool
	// must not report the rival's identity as its own creation.
	rival := "#999999"
	sets := &fakeChangeSets{out: &service.ChangeSetOutcome{ID: "cs-9", State: "done", Level: service.LevelAuto, Report: "1 of 1 ran."}}
	sets.propose = func([]service.ChangeCall) {
		if _, err := s.CreateWorkspace(context.Background(), store.Workspace{Name: "harbour", Color: &rival}); err != nil {
			t.Fatal(err)
		}
	}
	taskID, executionID := seedReeve(t, s)
	session := connectMCP(t, cli.MCPOptions{Store: s, TaskID: taskID, ExecutionID: executionID, Reeve: &cli.MCPReeve{ChangeSets: sets}})

	got := callMCP(t, session, "create_workspace", map[string]any{"name": "Harbour", "color": "#2DD4BF"})
	if !got.IsError {
		t.Fatalf("unverified done claimed success: %q", mcpText(got))
	}
	if text := mcpText(got); strings.Contains(text, "#999999") {
		t.Fatalf("unverified done reported the rival's colour: %q", text)
	}
}

func TestCreateWorkspaceDoneConflictReportsExisting(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	rival := "#999999"
	sets := &fakeChangeSets{out: &service.ChangeSetOutcome{
		ID: "cs-9", State: "done", Report: "1 of 1 ran.",
		Results: []service.CallResult{{Call: 1, State: "ran", Status: 409, Detail: `{"error":"already exists"}`}},
	}}
	sets.propose = func([]service.ChangeCall) {
		if _, err := s.CreateWorkspace(context.Background(), store.Workspace{Name: "harbour", Color: &rival}); err != nil {
			t.Fatal(err)
		}
	}
	taskID, executionID := seedReeve(t, s)
	session := connectMCP(t, cli.MCPOptions{Store: s, TaskID: taskID, ExecutionID: executionID, Reeve: &cli.MCPReeve{ChangeSets: sets}})

	got := callMCP(t, session, "create_workspace", map[string]any{"name": "Harbour", "color": "#2DD4BF"})
	if got.IsError {
		t.Fatalf("conflict done failed: %s", mcpText(got))
	}
	if text := mcpText(got); !strings.Contains(text, "already exists") || !strings.Contains(text, "#999999") {
		t.Fatalf("conflict result %q", text)
	}
}

func TestCreateWorkspaceFailedUnrelatedDoesNotBecomeDuplicate(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	// A rival row appears while the set runs, but our call failed
	// with a 500: that is a failure, not a duplicate success.
	rival := "#999999"
	sets := &fakeChangeSets{out: &service.ChangeSetOutcome{
		ID: "cs-9", State: "failed", Report: "the call failed (500)",
		Results: []service.CallResult{{Call: 1, State: "failed", Status: 500, Detail: "boom"}},
	}}
	sets.propose = func([]service.ChangeCall) {
		if _, err := s.CreateWorkspace(context.Background(), store.Workspace{Name: "harbour", Color: &rival}); err != nil {
			t.Fatal(err)
		}
	}
	taskID, executionID := seedReeve(t, s)
	session := connectMCP(t, cli.MCPOptions{Store: s, TaskID: taskID, ExecutionID: executionID, Reeve: &cli.MCPReeve{ChangeSets: sets}})

	got := callMCP(t, session, "create_workspace", map[string]any{"name": "Harbour", "color": "#2DD4BF"})
	if !got.IsError {
		t.Fatalf("unrelated failure claimed duplicate success: %q", mcpText(got))
	}
}

func TestCreateWorkspaceFailedConflictReportsExisting(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	rival := "#999999"
	sets := &fakeChangeSets{out: &service.ChangeSetOutcome{
		ID: "cs-9", State: "failed", Report: "the call failed (409)",
		Results: []service.CallResult{{Call: 1, State: "failed", Status: 409, Detail: `{"error":"already exists"}`}},
	}}
	sets.propose = func([]service.ChangeCall) {
		if _, err := s.CreateWorkspace(context.Background(), store.Workspace{Name: "harbour", Color: &rival}); err != nil {
			t.Fatal(err)
		}
	}
	taskID, executionID := seedReeve(t, s)
	session := connectMCP(t, cli.MCPOptions{Store: s, TaskID: taskID, ExecutionID: executionID, Reeve: &cli.MCPReeve{ChangeSets: sets}})

	got := callMCP(t, session, "create_workspace", map[string]any{"name": "Harbour", "color": "#2DD4BF"})
	if got.IsError {
		t.Fatalf("409 failure reported as an error: %s", mcpText(got))
	}
	if text := mcpText(got); !strings.Contains(text, "already exists") || !strings.Contains(text, "#999999") {
		t.Fatalf("409 result %q", text)
	}
}

func TestCreateWorkspaceApprovedReturnsPending(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	sets := &fakeChangeSets{out: &service.ChangeSetOutcome{ID: "cs-5", State: "approved", ApprovalID: "ap-5", Level: service.LevelApprove}}
	taskID, executionID := seedReeve(t, s)
	session := connectMCP(t, cli.MCPOptions{Store: s, TaskID: taskID, ExecutionID: executionID, Reeve: &cli.MCPReeve{ChangeSets: sets}})

	got := callMCP(t, session, "create_workspace", map[string]any{"name": "Harbour"})
	if got.IsError {
		t.Fatalf("approved is not an error: %s", mcpText(got))
	}
	if text := mcpText(got); !strings.Contains(text, "pending") || !strings.Contains(text, "not created yet") {
		t.Fatalf("approved result %q", text)
	}
	ws, _ := s.ListWorkspaces(context.Background())
	if len(ws) != 0 {
		t.Fatalf("an approved (unrun) creation persisted %+v", ws)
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

// A real change-set service at level auto applies the POST through the
// real board handler and answers done; the tool must report the id,
// name and colour that applied response carried.
func TestCreateWorkspaceAutoApplyReturnsCreatedIdentity(t *testing.T) {
	s := newTestStore(t)
	board := service.NewBoardService(s, events.New())
	handler := server.New(board, nil, nil, ":0").Handler()
	changes := service.NewChangeSetService(service.ChangeSetOptions{
		Store:     s,
		Approvals: service.NewApprovalService(s, service.ApprovalServiceOptions{}),
		Settings:  service.NewSettingsService(s, nil),
		Classify: func(method, path string, _ []byte) (string, string) {
			return "change", "Change " + path
		},
		Run: func(_ context.Context, method, path string, body []byte) (int, string, error) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(method, path, bytes.NewReader(body)))
			return rec.Code, rec.Body.String(), nil
		},
		Notify: func(context.Context, string, string) {},
	})
	changes.Register()
	ctx := context.Background()
	if err := s.SetSetting(ctx, "reeve.levels.change", json.RawMessage(`"auto"`), "test"); err != nil {
		t.Fatal(err)
	}
	taskID, executionID := seedReeve(t, s)
	session := connectMCP(t, cli.MCPOptions{Store: s, TaskID: taskID, ExecutionID: executionID, Reeve: &cli.MCPReeve{ChangeSets: changes}})

	got := callMCP(t, session, "create_workspace", map[string]any{"name": "Harbour", "color": "#2DD4BF"})
	if got.IsError {
		t.Fatalf("auto-applied creation failed: %s", mcpText(got))
	}
	if text := mcpText(got); !strings.Contains(text, "Created workspace") || !strings.Contains(text, "id 1") || !strings.Contains(text, "#2DD4BF") {
		t.Fatalf("auto-applied result %q", text)
	}
	ws, _ := s.ListWorkspaces(ctx)
	if len(ws) != 1 || ws[0].Name != "Harbour" || ws[0].Color == nil || *ws[0].Color != "#2DD4BF" {
		t.Fatalf("persisted workspaces = %+v", ws)
	}
}
