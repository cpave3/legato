package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/storetest"
)

func yamlCatalog(t *testing.T, file string) *ReviewPresetCatalog {
	t.Helper()
	settings := NewSettingsService(storetest.New(t), func() (*config.Config, error) { return config.LoadBytes([]byte(file)) })
	return NewReviewPresetCatalog(settings)
}

func listedPreset(t *testing.T, l ReviewPresetListing, name string) ReviewPresetListed {
	t.Helper()
	for _, p := range l.Presets {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("no preset %q in %+v", name, l.Presets)
	return ReviewPresetListed{}
}

func TestTheListingHoldsTheDefaultAndEachPresetAsYAML(t *testing.T) {
	t.Parallel()
	catalog := yamlCatalog(t, "review_passes:\n  presets: [{name: strict, description: Strict, extends: legato-v1, stages: {rules: [shape]}}]\n")
	ctx := context.Background()
	if err := catalog.SaveYAML(ctx, "mine", "extends: strict\nstages:\n  prompt: header\n", "test"); err != nil {
		t.Fatal(err)
	}
	l, err := catalog.Listing(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if l.Default != config.DefaultReviewPreset {
		t.Fatalf("default = %q", l.Default)
	}
	names := []string{}
	for _, p := range l.Presets {
		names = append(names, p.Name)
	}
	if !slices.Equal(names, []string{"legato-v1", "scoped", "scoped+fingerprints", "scoped+groups", "scoped+nits", "strict", "mine"}) {
		t.Fatalf("presets = %v", names)
	}
	builtin := listedPreset(t, l, "legato-v1")
	if builtin.Source != ReviewPresetBuiltin || !builtin.Valid || builtin.Digest == "" ||
		!strings.Contains(builtin.YAML, "stages:") || !strings.Contains(builtin.YAML, "publisher: github") {
		t.Fatalf("legato-v1 = %+v", builtin)
	}
	strict := listedPreset(t, l, "strict")
	if strict.Source != ReviewPresetFromConfig || strict.YAML != "description: Strict\nextends: legato-v1\nstages:\n  rules: shape\n" {
		t.Fatalf("strict = %+v\n%s", strict, strict.YAML)
	}
	mine := listedPreset(t, l, "mine")
	if mine.Source != ReviewPresetSaved || !mine.Valid || mine.YAML != "extends: strict\nstages:\n  prompt: header\n" {
		t.Fatalf("mine = %+v\n%s", mine, mine.YAML)
	}
}

func TestSavingAReviewPresetAsYAML(t *testing.T) {
	t.Parallel()
	catalog := yamlCatalog(t, "review_passes:\n  presets: [{name: strict, extends: legato-v1}]\n")
	ctx := context.Background()

	if err := catalog.SaveYAML(ctx, " mine ", "name: mine\ndescription: Mine\nextends: legato-v1\nstages:\n  prompt: [header]\n", "test"); err != nil {
		t.Fatal(err)
	}
	got, err := catalog.Resolve(ctx, "mine")
	if err != nil || !slices.Equal(moduleNames(got.Modules(ReviewPromptSectionsStage)), []string{"header"}) {
		t.Fatalf("Resolve(mine) = %+v, %v", got, err)
	}

	refusals := map[string]struct{ text, want string }{
		"invalid":     {"extends: legato-v1\nstages:\n  publisher: []\n", "takes exactly one module"},
		"not yaml":    {"stages: [", "YAML"},
		"not a map":   {"- header\n", "want description, extends and stages"},
		"other name":  {"name: yours\nextends: legato-v1\n", `"yours"`},
		"shape":       {"extends: legato-v1\nstages:\n  prompt: [{module: header, colour: red}]\n", `unknown field "colour"`},
		"unknown key": {"extends: legato-v1\nstage: {}\n", `unknown field "stage"`},
	}
	for label, c := range refusals {
		if err := catalog.SaveYAML(ctx, "other", c.text, "test"); !errors.Is(err, ErrReviewPresetInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want ErrReviewPresetInvalid with %q", label, err, c.want)
		}
	}
	if err := catalog.SaveYAML(ctx, "strict", "extends: legato-v1\n", "test"); !errors.Is(err, config.ErrEntryPinned) {
		t.Fatalf("config.yaml's preset saved over: err = %v", err)
	}
	if err := catalog.SaveYAML(ctx, "legato-v1", "extends: strict\n", "test"); !errors.Is(err, ErrReviewPresetInvalid) || !strings.Contains(err.Error(), "reserved") {
		t.Fatalf("a built-in preset saved over: err = %v", err)
	}
	if l, _ := catalog.Listing(ctx); len(l.Presets) != 7 {
		t.Fatalf("a refused preset was kept: %+v", l.Presets)
	}
}

func TestCreatingAReviewPresetNeverReplacesASavedOne(t *testing.T) {
	t.Parallel()
	catalog := yamlCatalog(t, "review_passes:\n  presets: [{name: strict, extends: legato-v1}]\n")
	ctx := context.Background()
	if err := catalog.CreateYAML(ctx, "mine", "description: First\nextends: legato-v1\n", "test"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"mine", " Mine "} {
		if err := catalog.CreateYAML(ctx, name, "description: Second\nextends: legato-v1\n", "test"); !errors.Is(err, ErrReviewPresetExists) || !strings.Contains(err.Error(), "mine") {
			t.Fatalf("CreateYAML(%q) again: err = %v", name, err)
		}
	}
	if l, _ := catalog.Listing(ctx); listedPreset(t, l, "mine").Description != "First" {
		t.Fatalf("mine was replaced: %+v", l.Presets)
	}
	if err := catalog.CreateYAML(ctx, "strict", "extends: legato-v1\n", "test"); !errors.Is(err, config.ErrEntryPinned) {
		t.Fatalf("config.yaml's preset: err = %v", err)
	}
}

func TestDeletingASavedReviewPreset(t *testing.T) {
	t.Parallel()
	catalog := yamlCatalog(t, "review_passes:\n  presets: [{name: strict, extends: legato-v1}]\n")
	ctx := context.Background()
	if err := catalog.SaveYAML(ctx, "mine", "extends: legato-v1\n", "test"); err != nil {
		t.Fatal(err)
	}
	if err := catalog.Delete(ctx, "mine"); err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.Resolve(ctx, "mine"); !errors.Is(err, ErrReviewPresetNotFound) {
		t.Fatalf("a deleted preset resolves: err = %v", err)
	}
	if err := catalog.Delete(ctx, "strict"); !errors.Is(err, config.ErrEntryPinned) {
		t.Fatalf("config.yaml's preset deleted: err = %v", err)
	}
}

// A built-in preset that extends another lists its YAML as config.yaml
// would give it: extends, and only the stages it replaces. Saved as a
// preset of its own, that YAML is the same preset, and still follows the
// one it extends.
func TestABuiltinPresetThatExtendsAnotherListsOnlyTheStagesItReplaces(t *testing.T) {
	t.Parallel()
	catalog := yamlCatalog(t, "")
	ctx := context.Background()
	l, err := catalog.Listing(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if v1 := listedPreset(t, l, "legato-v1"); strings.Contains(v1.YAML, "extends") {
		t.Fatalf("legato-v1 extends nothing:\n%s", v1.YAML)
	}
	scoped := listedPreset(t, l, "scoped")
	if !strings.HasPrefix(scoped.YAML, "extends: legato-v1\nstages:\n") {
		t.Fatalf("scoped YAML does not extend legato-v1:\n%s", scoped.YAML)
	}
	for _, kept := range []string{"publisher:", "runner:", "rules:", "baseline:", "partition:", "skip:"} {
		if strings.Contains(scoped.YAML, kept) {
			t.Fatalf("scoped YAML gives legato-v1's %s stage:\n%s", kept, scoped.YAML)
		}
	}
	if err := catalog.SaveYAML(ctx, "copy", scoped.YAML, "test"); err != nil {
		t.Fatal(err)
	}
	got, err := catalog.Resolve(ctx, "copy")
	if err != nil {
		t.Fatal(err)
	}
	for _, stage := range ReviewStages {
		if g, w := moduleNames(got.Modules(stage)), moduleNames(scoped.Preset.Modules(stage)); !slices.Equal(g, w) {
			t.Errorf("copy of scoped, stage %s = %v, want %v", stage, g, w)
		}
	}
}
