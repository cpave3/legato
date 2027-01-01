package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// A Settings save of a case variant of a board-only workspace is a
// duplicate quick-create, not an edit of a configured workspace: it
// must adopt the existing row, keeping its ID, canonical name,
// non-default colour and task assignments, and must not wipe the
// colour just because the Settings entry omits one.
func TestSettingsSaveCaseVariantPreservesBoardOnlyWorkspace(t *testing.T) {
	t.Parallel()
	settings, db := effectsSettings(t)
	ctx := context.Background()
	ApplyWorkspaceChanges(settings, db, nil)
	board := NewBoardService(db, events.New())

	created, exists, err := board.CreateWorkspace(ctx, CreateWorkspaceInput{Name: "Harbour", Color: "#111111"})
	if err != nil || exists {
		t.Fatalf("board create = %+v exists=%v err=%v", created, exists, err)
	}
	if err := db.CreateTask(ctx, store.Task{ID: "t-harbour", Title: "Assigned", Status: "Backlog", WorkspaceID: &created.ID}); err != nil {
		t.Fatal(err)
	}

	// The same workspace added to Settings under a different case,
	// with a folder but no colour.
	if _, err := settings.SaveEntry(ctx, "workspaces", "harbour", json.RawMessage(`{"path": "~/harbour"}`), "web"); err != nil {
		t.Fatal(err)
	}

	ws, err := db.ListWorkspaces(ctx)
	if err != nil || len(ws) != 1 {
		t.Fatalf("workspaces = %+v err %v, want the one board-created row", ws, err)
	}
	if ws[0].ID != created.ID || ws[0].Name != "Harbour" || ws[0].Color == nil || *ws[0].Color != "#111111" {
		t.Fatalf("seed overwrote the board-only workspace: %+v", ws[0])
	}
	task, err := db.GetTask(ctx, "t-harbour")
	if err != nil || task.WorkspaceID == nil || *task.WorkspaceID != created.ID {
		t.Fatalf("task assignment moved: %+v err %v", task, err)
	}

	// Reapplying the same Settings entry is a no-op for the row.
	if _, err := settings.SaveEntry(ctx, "workspaces", "harbour", json.RawMessage(`{"path": "~/harbour"}`), "web"); err != nil {
		t.Fatal(err)
	}
	ws, _ = db.ListWorkspaces(ctx)
	if len(ws) != 1 || ws[0].ID != created.ID || ws[0].Color == nil || *ws[0].Color != "#111111" {
		t.Fatalf("reapply changed the row: %+v", ws)
	}
}

// An intentional Settings edit of an already-configured workspace
// still applies: a new colour reaches the same row, ID unchanged.
func TestSettingsEditOfConfiguredWorkspaceUpdatesColourAndKeepsID(t *testing.T) {
	t.Parallel()
	settings, db := effectsSettings(t)
	ctx := context.Background()
	ApplyWorkspaceChanges(settings, db, nil)

	if _, err := settings.SaveEntry(ctx, "workspaces", "Work", json.RawMessage(`{"color": "#111111"}`), "web"); err != nil {
		t.Fatal(err)
	}
	first, _ := db.ListWorkspaces(ctx)
	if _, err := settings.SaveEntry(ctx, "workspaces", "Work", json.RawMessage(`{"color": "#222222"}`), "web"); err != nil {
		t.Fatal(err)
	}
	ws, _ := db.ListWorkspaces(ctx)
	if len(ws) != 1 || ws[0].ID != first[0].ID || ws[0].Color == nil || *ws[0].Color != "#222222" {
		t.Fatalf("explicit edit = %+v, want same ID with the new colour", ws)
	}
}

// An incidental reseed — ApplyAll, or a restart seeding the same
// config — must not silently overwrite a colour an entry omits.
func TestIncidentalReseedWithOmittedColourPreservesExisting(t *testing.T) {
	t.Parallel()
	s := storetest.New(t)
	ctx := context.Background()

	if err := SeedWorkspaces(ctx, s, []config.WorkspaceConfig{
		{Name: "Work", Color: "#111111"},
		{Name: "Personal", Color: "#222222"},
	}); err != nil {
		t.Fatal(err)
	}
	// Reseed the same config with colours omitted.
	if err := SeedWorkspaces(ctx, s, []config.WorkspaceConfig{
		{Name: "Work"},
		{Name: "Personal"},
	}); err != nil {
		t.Fatal(err)
	}
	ws, _ := s.ListWorkspaces(ctx)
	if len(ws) != 2 {
		t.Fatalf("workspaces = %+v, want 2", ws)
	}
	if ws[0].Name != "Work" || ws[0].Color == nil || *ws[0].Color != "#111111" || ws[0].SortOrder != 0 {
		t.Fatalf("Work after reseed = %+v", ws[0])
	}
	if ws[1].Name != "Personal" || ws[1].Color == nil || *ws[1].Color != "#222222" || ws[1].SortOrder != 1 {
		t.Fatalf("Personal after reseed = %+v", ws[1])
	}
}

// A pinned (config.yaml) entry that case-matches a board-only
// workspace at startup adopts the existing row: same ID and colour,
// task assignments intact, and the configured default resolves to
// that row.
func TestStartupSeedOfPinnedCaseVariantPreservesBoardOnlyWorkspace(t *testing.T) {
	t.Parallel()
	s := storetest.New(t)
	ctx := context.Background()
	board := NewBoardService(s, events.New())

	created, _, err := board.CreateWorkspace(ctx, CreateWorkspaceInput{Name: "Harbour", Color: "#111111"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateTask(ctx, store.Task{ID: "t-harbour", Title: "Assigned", Status: "Backlog", WorkspaceID: &created.ID}); err != nil {
		t.Fatal(err)
	}

	pinned, err := config.LoadBytes([]byte("workspaces:\n  - name: harbour\n    path: ~/harbour\ndefault_workspace: harbour\n"))
	if err != nil {
		t.Fatal(err)
	}
	defaults, err := SeedAndResolveWorkspaceDefaults(ctx, s, pinned)
	if err != nil {
		t.Fatal(err)
	}
	if defaults.Task == nil || *defaults.Task != created.ID {
		t.Fatalf("default resolved to %+v, want the board-created workspace %d", defaults, created.ID)
	}
	ws, _ := s.ListWorkspaces(ctx)
	if len(ws) != 1 || ws[0].ID != created.ID || ws[0].Name != "Harbour" || ws[0].Color == nil || *ws[0].Color != "#111111" {
		t.Fatalf("startup seed overwrote the board-only workspace: %+v", ws)
	}
	task, err := s.GetTask(ctx, "t-harbour")
	if err != nil || task.WorkspaceID == nil || *task.WorkspaceID != created.ID {
		t.Fatalf("task assignment moved: %+v err %v", task, err)
	}
}
