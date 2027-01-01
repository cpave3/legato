package service

import (
	"context"

	"github.com/cpave3/legato/config"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

func TestCreateWorkspaceTrimsNameAndDefaultsColor(t *testing.T) {
	t.Parallel()
	_, _, svc := setupTestBoard(t)
	ctx := context.Background()

	got, exists, err := svc.CreateWorkspace(ctx, CreateWorkspaceInput{Name: "  Harbour  "})
	if err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Fatal("a new workspace reported as existing")
	}
	if got.Name != "Harbour" || got.Color != DefaultWorkspaceColor || got.ID == 0 {
		t.Fatalf("created = %+v", got)
	}

	ws, err := svc.ListWorkspaces(ctx)
	if err != nil || len(ws) != 1 || ws[0].Name != "Harbour" {
		t.Fatalf("listed = %+v, err %v", ws, err)
	}
}

func TestCreateWorkspaceKeepsExplicitColorAndSpaces(t *testing.T) {
	t.Parallel()
	s, _, svc := setupTestBoard(t)
	ctx := context.Background()

	got, _, err := svc.CreateWorkspace(ctx, CreateWorkspaceInput{Name: "My Project", Color: "#2DD4BF"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "My Project" || got.Color != "#2DD4BF" {
		t.Fatalf("created = %+v", got)
	}
	// A task can be placed in the new workspace by its ID.
	if err := s.CreateTask(ctx, store.Task{ID: "t1", Title: "One", Status: "Backlog", WorkspaceID: &got.ID}); err != nil {
		t.Fatal(err)
	}
}

func TestCreateWorkspaceRejectsBlankAndInvalidColor(t *testing.T) {
	t.Parallel()
	_, _, svc := setupTestBoard(t)
	ctx := context.Background()

	for _, name := range []string{"", "   "} {
		if _, _, err := svc.CreateWorkspace(ctx, CreateWorkspaceInput{Name: name}); err == nil || !strings.Contains(err.Error(), "blank") {
			t.Fatalf("name %q: err = %v, want blank rejection", name, err)
		}
	}
	for _, color := range []string{"red", "#12", "#gggggg", "4A9EEF", "#12345"} {
		if _, _, err := svc.CreateWorkspace(ctx, CreateWorkspaceInput{Name: "Harbour", Color: color}); err == nil || !strings.Contains(err.Error(), "color") {
			t.Fatalf("color %q: err = %v, want color rejection", color, err)
		}
	}
	// A rejected attempt writes nothing.
	ws, _ := svc.ListWorkspaces(ctx)
	if len(ws) != 0 {
		t.Fatalf("rejected creations persisted %+v", ws)
	}
}

func TestCreateWorkspaceReturnsExistingCaseInsensitivelyWithoutMutation(t *testing.T) {
	t.Parallel()
	s, _, svc := setupTestBoard(t)
	ctx := context.Background()

	first, _, err := svc.CreateWorkspace(ctx, CreateWorkspaceInput{Name: "Work", Color: "#111111"})
	if err != nil {
		t.Fatal(err)
	}
	second, exists, err := svc.CreateWorkspace(ctx, CreateWorkspaceInput{Name: "  work ", Color: "#222222"})
	if err != nil {
		t.Fatal(err)
	}
	if !exists || second.ID != first.ID || second.Name != "Work" || second.Color != "#111111" {
		t.Fatalf("duplicate = %+v exists=%v, want existing %+v", second, exists, first)
	}
	ws, _ := s.ListWorkspaces(ctx)
	if len(ws) != 1 {
		t.Fatalf("duplicate created a row: %+v", ws)
	}
}

func TestCreateWorkspaceDuplicateAgainstSeededWorkspace(t *testing.T) {
	t.Parallel()
	s, _, svc := setupTestBoard(t)
	ctx := context.Background()

	// A workspace that exists only because config seeded it (pinned) is
	// still a duplicate, and its colour is not overwritten.
	seeded, err := s.CreateWorkspace(ctx, store.Workspace{Name: "Personal", Color: strPtr("#00ff00")})
	if err != nil {
		t.Fatal(err)
	}
	got, exists, err := svc.CreateWorkspace(ctx, CreateWorkspaceInput{Name: "PERSONAL", Color: "#ff0000"})
	if err != nil {
		t.Fatal(err)
	}
	if !exists || got.ID != seeded || got.Color != "#00ff00" {
		t.Fatalf("duplicate of seeded = %+v exists=%v", got, exists)
	}
}

func TestSeedWorkspacesAfterBoardCreationKeepsIDAndTaskAssignment(t *testing.T) {
	t.Parallel()
	s, _, svc := setupTestBoard(t)
	ctx := context.Background()

	// A board-only workspace with a task assigned to it.
	created, _, err := svc.CreateWorkspace(ctx, CreateWorkspaceInput{Name: "Harbour", Color: "#111111"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateTask(ctx, store.Task{ID: "t-harbour", Title: "Assigned", Status: "Backlog", WorkspaceID: &created.ID}); err != nil {
		t.Fatal(err)
	}

	// Later, Settings seeds a case variant with a different colour:
	// same row, same ID, the task stays put.
	if err := SeedWorkspaces(ctx, s, []config.WorkspaceConfig{{Name: "harbour", Color: "#222222"}}); err != nil {
		t.Fatal(err)
	}
	task, err := s.GetTask(ctx, "t-harbour")
	if err != nil || task.WorkspaceID == nil || *task.WorkspaceID != created.ID {
		t.Fatalf("task assignment moved: %+v err %v", task, err)
	}
	ws, _ := s.ListWorkspaces(ctx)
	if len(ws) != 1 || ws[0].ID != created.ID || ws[0].Name != "Harbour" {
		t.Fatalf("workspaces = %+v, want the one board-created row", ws)
	}
}
