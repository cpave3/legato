package service

import (
	"context"
	"encoding/json"
	"strings"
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

// Each applied change keeps an audit row: what changed and how it applied,
// never the value.
func TestEachAppliedChangeKeepsAnAuditRow(t *testing.T) {
	t.Parallel()
	settings, db := effectsSettings(t)
	ctx := context.Background()
	ApplyWorkspaceChanges(settings, db, nil)
	if _, err := settings.SaveEntry(ctx, "workspaces", "Side", json.RawMessage(`{"color": "#2DD4BF"}`), "web"); err != nil {
		t.Fatal(err)
	}
	if _, err := settings.SaveEntry(ctx, "agents.tmux_options", "mouse", json.RawMessage(`"on"`), "reeve"); err != nil {
		t.Fatal(err)
	}
	if err := settings.Set(ctx, "web.tint", json.RawMessage(`"teal"`), "web"); err != nil {
		t.Fatal(err)
	}
	v, err := settings.Get(ctx, "web.tint")
	if err != nil {
		t.Fatal(err)
	}
	settings.AppliedSetting(ctx, v, ChangeChanged, "web")
	rows, err := db.ListSettingChanges(ctx, 10)
	if err != nil || len(rows) != 3 {
		t.Fatalf("rows = %+v, %v", rows, err)
	}
	got := []string{}
	for _, r := range rows {
		got = append(got, r.Setting+"/"+r.Name+" "+r.Applies+" "+r.ChangedBy)
		if strings.Contains(r.Detail, "2DD4BF") || strings.Contains(r.Detail, "teal") {
			t.Errorf("a value in the audit: %+v", r)
		}
	}
	if want := "web.tint/ now web,agents.tmux_options/mouse new_sessions reeve,workspaces/Side now web"; strings.Join(got, ",") != want {
		t.Fatalf("rows = %q\nwant %q", strings.Join(got, ","), want)
	}
}
