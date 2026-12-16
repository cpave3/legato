package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// effectsSettings is a settings service over a fresh database and an
// empty config.yaml.
func effectsSettings(t *testing.T) (*SettingsService, *store.Store) {
	t.Helper()
	db := storetest.New(t)
	return NewSettingsService(db, func() (*config.Config, error) { return config.LoadBytes(nil) }), db
}

func TestAListWithNoApplierSaysWhatItsModeDoes(t *testing.T) {
	t.Parallel()
	settings, _ := effectsSettings(t)
	effects, err := settings.SaveEntry(context.Background(), "agents.tmux_options", "mouse", json.RawMessage(`"on"`), "web")
	if err != nil || len(effects) != 1 || effects[0].Applies != AppliesNewSessions {
		t.Fatalf("effects = %+v, %v", effects, err)
	}
}

func TestASavedWorkspaceIsOnTheBoardAtOnce(t *testing.T) {
	t.Parallel()
	settings, db := effectsSettings(t)
	ctx := context.Background()
	told := 0
	ApplyWorkspaceChanges(settings, db, func() { told++ })

	effects, err := settings.SaveEntry(ctx, "workspaces", "Side", json.RawMessage(`{"color": "#2DD4BF"}`), "web")
	if err != nil || len(effects) != 1 || effects[0].Applies != AppliesNow {
		t.Fatalf("effects = %+v, %v", effects, err)
	}
	workspaces, err := db.ListWorkspaces(ctx)
	if err != nil || len(workspaces) != 1 || workspaces[0].Name != "Side" || workspaces[0].Color == nil || *workspaces[0].Color != "#2DD4BF" {
		t.Fatalf("workspaces = %+v, %v", workspaces, err)
	}
	if told != 1 {
		t.Fatalf("the board was told %d times", told)
	}
	effects, err = settings.RemoveEntry(ctx, "workspaces", "Side", "web")
	if err != nil || len(effects) != 1 || effects[0].Change != ChangeRemoved || effects[0].Applies != AppliesNow {
		t.Fatalf("removal effects = %+v, %v", effects, err)
	}
}
