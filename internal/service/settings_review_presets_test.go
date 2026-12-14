package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/storetest"
)

// A review preset saved in Settings may not take the name of one in
// config.yaml, nor a built-in preset's; one of a new name applies.
func TestASavedReviewPresetPinnedByTheFileIsRefused(t *testing.T) {
	settings, db := newSettingsFixture(t, "review_passes:\n  presets:\n    - name: strict\n      extends: legato-v1\n")
	ctx := context.Background()
	const list = "review_passes.presets"
	if err := settings.SetEntry(ctx, list, "STRICT", json.RawMessage(`{"extends":"legato-v1"}`), "web"); !errors.Is(err, config.ErrEntryPinned) {
		t.Fatalf("a saved preset of the file's name: err = %v, want ErrEntryPinned", err)
	}
	if err := settings.SetEntry(ctx, list, "scoped", json.RawMessage(`{}`), "web"); err == nil || !strings.Contains(err.Error(), "built-in preset") {
		t.Fatalf("a saved preset of a built-in name: err = %v", err)
	}
	if err := settings.SetEntry(ctx, list, "stricter", json.RawMessage(`{"extends":"strict","stages":{"rules":["shape"]}}`), "web"); err != nil {
		t.Fatal(err)
	}
	if err := settings.DeleteEntry(ctx, list, "strict"); !errors.Is(err, config.ErrEntryPinned) {
		t.Fatalf("removing the file's preset: err = %v", err)
	}
	cfg, _ := config.Load()
	if err := ApplySettings(ctx, db, cfg, nil); err != nil {
		t.Fatal(err)
	}
	if got := cfg.ReviewPasses.Presets; len(got) != 2 || got[1].Name != "stricter" || got[1].Stages["rules"][0].Module != "shape" {
		t.Fatalf("presets applied = %+v", got)
	}
}

// A Settings edit that would leave review_passes.preset naming no usable
// review preset is refused when it is saved, with the reason (LEG-1073):
// such a value would otherwise be accepted live and refused at every later
// start.
func TestSettingsRefuseAnEditThatLeavesTheDefaultReviewPresetUnusable(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	settings := NewSettingsService(db, func() (*config.Config, error) { return config.LoadBytes(nil) })
	ctx := context.Background()
	str := func(s string) json.RawMessage { b, _ := json.Marshal(s); return b }

	for _, name := range []string{"scoped+later", "nowhere"} {
		if err := settings.Set(ctx, "review_passes.preset", str(name), "test"); err == nil || !strings.Contains(err.Error(), "no such review preset") {
			t.Errorf("preset %q saved: err = %v", name, err)
		}
	}
	err := settings.SetEntry(ctx, reviewPresetList, "bad", json.RawMessage(`{"extends":"legato-v1","stages":{"runner":[]}}`), "test")
	if err == nil || !strings.Contains(err.Error(), "takes exactly one module") {
		t.Errorf("an invalid preset saved: err = %v", err)
	}
	if err := settings.SetEntry(ctx, reviewPresetList, "base", json.RawMessage(`{"extends":"legato-v1"}`), "test"); err != nil {
		t.Fatal(err)
	}
	if err := settings.SetEntry(ctx, reviewPresetList, "mine", json.RawMessage(`{"extends":"base"}`), "test"); err != nil {
		t.Fatal(err)
	}
	if err := settings.Set(ctx, "review_passes.preset", str("mine"), "test"); err != nil {
		t.Fatal(err)
	}

	if err := settings.DeleteEntry(ctx, reviewPresetList, "base"); err == nil || !strings.Contains(err.Error(), "review_passes.preset") {
		t.Errorf("the preset the default extends deleted: err = %v", err)
	}
	if err := settings.DeleteEntry(ctx, reviewPresetList, "mine"); err == nil || !strings.Contains(err.Error(), "no such review preset") {
		t.Errorf("the default's preset deleted: err = %v", err)
	}
	if err := settings.RenameEntry(ctx, reviewPresetList, "mine", "other", "test"); err == nil {
		t.Error("the default's preset renamed away")
	}
	err = settings.SetEntry(ctx, reviewPresetList, "base", json.RawMessage(`{"extends":"legato-v1","stages":{"publisher":[]}}`), "test")
	if err == nil || !strings.Contains(err.Error(), "takes exactly one module") {
		t.Errorf("the default's parent broken: err = %v", err)
	}

	if err := settings.Set(ctx, "review_passes.preset", str("legato-v1"), "test"); err != nil {
		t.Fatal(err)
	}
	if err := settings.DeleteEntry(ctx, reviewPresetList, "mine"); err != nil {
		t.Errorf("a preset no default names not deleted: %v", err)
	}
	cfg, err := settings.Effective(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckDefaultReviewPreset(cfg, BuiltinReviewModules()); err != nil {
		t.Fatalf("the saved settings leave the default unusable: %v", err)
	}
}
