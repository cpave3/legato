package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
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
