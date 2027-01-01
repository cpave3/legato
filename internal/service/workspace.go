package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

// DefaultWorkspaceColor is the colour a workspace created without one
// gets: the same indigo the board uses for a new workflow.
const DefaultWorkspaceColor = "#6366f1"

// ErrInvalidWorkspace marks a workspace creation refused by validation,
// as distinct from a store failure.
var ErrInvalidWorkspace = errors.New("invalid workspace")

var workspaceColorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{3}([0-9a-fA-F]{3})?$`)

// ValidateWorkspaceName trims a workspace name and refuses a blank one.
// Names with spaces are kept as typed, apart from surrounding whitespace.
func ValidateWorkspaceName(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", fmt.Errorf("%w: workspace name must not be blank", ErrInvalidWorkspace)
	}
	return trimmed, nil
}

// NormalizeWorkspaceColor trims a workspace colour, applies the default
// when none is given, and refuses anything that is not a #RGB or #RRGGBB
// hex colour.
func NormalizeWorkspaceColor(color string) (string, error) {
	trimmed := strings.TrimSpace(color)
	if trimmed == "" {
		return DefaultWorkspaceColor, nil
	}
	if !workspaceColorPattern.MatchString(trimmed) {
		return "", fmt.Errorf("%w: workspace color %q must be a hex color like #4A9EEF", ErrInvalidWorkspace, trimmed)
	}
	return trimmed, nil
}

// CreateWorkspaceInput is a workspace to create: a name, and an optional
// colour (the default when empty).
type CreateWorkspaceInput struct {
	Name  string
	Color string
}

// FindWorkspaceByName finds a workspace by name, ignoring case and
// surrounding whitespace: the duplicate check every creation reuses, so
// a name seeded from config and a board-only name count alike.
func FindWorkspaceByName(workspaces []Workspace, name string) (Workspace, bool) {
	want := strings.ToLower(strings.TrimSpace(name))
	if want == "" {
		return Workspace{}, false
	}
	for _, workspace := range workspaces {
		if strings.ToLower(strings.TrimSpace(workspace.Name)) == want {
			return workspace, true
		}
	}
	return Workspace{}, false
}

// WorkspaceDefaults contains resolved workspace IDs for user task creation and provider imports.
type WorkspaceDefaults struct {
	Task   *int
	Import *int
}

// SeedAndResolveWorkspaceDefaults prepares configured workspaces and resolves placement defaults.
func SeedAndResolveWorkspaceDefaults(ctx context.Context, s *store.Store, cfg *config.Config) (WorkspaceDefaults, error) {
	if err := SeedWorkspaces(ctx, s, cfg.Workspaces); err != nil {
		return WorkspaceDefaults{}, err
	}
	workspaces, err := s.ListWorkspaces(ctx)
	if err != nil {
		return WorkspaceDefaults{}, fmt.Errorf("listing workspaces: %w", err)
	}
	byName := make(map[string]int, len(workspaces))
	for _, workspace := range workspaces {
		byName[strings.ToLower(strings.TrimSpace(workspace.Name))] = workspace.ID
	}
	resolve := func(key, name string) (*int, error) {
		if name == "" {
			return nil, nil
		}
		id, exists := byName[strings.ToLower(strings.TrimSpace(name))]
		if !exists {
			return nil, fmt.Errorf("%s %q does not match a seeded workspace", key, name)
		}
		return &id, nil
	}

	taskDefault, err := resolve("default_workspace", cfg.DefaultWorkspace)
	if err != nil {
		return WorkspaceDefaults{}, err
	}
	importName := cfg.DefaultImportWorkspace
	if importName == "" {
		importName = cfg.DefaultWorkspace
	}
	importDefault, err := resolve("default_import_workspace", importName)
	if err != nil {
		return WorkspaceDefaults{}, err
	}
	return WorkspaceDefaults{Task: taskDefault, Import: importDefault}, nil
}

// SeedWorkspaces ensures all workspaces from config exist in the database.
func SeedWorkspaces(ctx context.Context, s *store.Store, workspaces []config.WorkspaceConfig) error {
	for i, w := range workspaces {
		var color *string
		if w.Color != "" {
			color = &w.Color
		}
		_, err := s.EnsureWorkspace(ctx, store.Workspace{
			Name:      w.Name,
			Color:     color,
			SortOrder: i,
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// ApplyWorkspaceChanges makes a workspace saved in the settings reach the
// board at once (LEG-1106): it is seeded into the workspaces table, which
// the web board reads on each request and the TUI with each reload of the
// board, and changed tells them to reload. A workspace removed from the
// settings stays on the board with its cards, as it does after a restart:
// seeding adds and updates, and never deletes.
func ApplyWorkspaceChanges(settings *SettingsService, db *store.Store, changed func()) {
	settings.SetEntryApplier("workspaces", func(ctx context.Context, effective *config.Config, change EntryChange) ([]SettingEffect, error) {
		if err := SeedWorkspaces(ctx, db, effective.Workspaces); err != nil {
			return nil, err
		}
		if changed != nil {
			changed()
		}
		if change.Name == "" {
			// ApplyAll: every workspace seeded again, none named.
			return nil, nil
		}
		e := SettingEffect{Setting: "workspaces", Name: change.Name, Change: change.Change, Applies: AppliesNow, Detail: "applied now: the board shows it"}
		if change.Change == ChangeRemoved {
			e.Detail = "applied now: it is no longer configured, but it stays on the board with its cards until they move"
		}
		return []SettingEffect{e}, nil
	})
}
