package service

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/storetest"
)

// presetConfig is a configuration with config.yaml's text file and the
// saved presets (name → JSON) the database adds.
func presetConfig(t *testing.T, file string, saved map[string]string) *config.Config {
	t.Helper()
	cfg, err := config.LoadBytes([]byte(file))
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) > 0 {
		entries := map[string]json.RawMessage{}
		for name, raw := range saved {
			entries[name] = json.RawMessage(raw)
		}
		if err := config.OverlayEntries(cfg, map[string]map[string]json.RawMessage{"review_passes.presets": entries}); err != nil {
			t.Fatal(err)
		}
	}
	return cfg
}

func presetNamed(t *testing.T, list []ReviewPresetEntry, name string) ReviewPresetEntry {
	t.Helper()
	for _, e := range list {
		if e.Name == name {
			return e
		}
	}
	t.Fatalf("no preset %q in %+v", name, list)
	return ReviewPresetEntry{}
}

func moduleNames(ms []ResolvedReviewModule) []string {
	out := []string{}
	for _, m := range ms {
		out = append(out, m.Name)
	}
	return out
}

func TestEveryConfigStageKeyNamesOneReviewStage(t *testing.T) {
	t.Parallel()
	seen := map[ReviewStage]bool{}
	for _, key := range config.ReviewStageNames() {
		stage, ok := reviewStageOfConfigKey[key]
		if !ok || stage.Kind() == ReviewStageUnknown {
			t.Fatalf("config stage key %q names no review stage", key)
		}
		if seen[stage] {
			t.Fatalf("two config stage keys name review stage %s", stage)
		}
		seen[stage] = true
	}
	if len(seen) != len(ReviewStages) {
		t.Fatalf("config stage keys name %d review stages, want %d", len(seen), len(ReviewStages))
	}
}

func TestTheCatalogListsBuiltinConfigAndSavedPresets(t *testing.T) {
	t.Parallel()
	cfg := presetConfig(t, "review_passes:\n  presets:\n    - {name: strict, description: firmer, extends: legato-v1}\n",
		map[string]string{"mine": `{"extends":"strict"}`})
	list := ReviewPresetsOf(cfg, BuiltinReviewModules())
	got := []string{}
	for _, e := range list {
		got = append(got, e.Name)
	}
	if !slices.Equal(got, []string{"legato-v1", "scoped", "scoped+fingerprints", "scoped+groups", "scoped+nits", "strict", "mine"}) {
		t.Fatalf("names = %v", got)
	}
	v1 := presetNamed(t, list, "legato-v1")
	if v1.Source != ReviewPresetBuiltin || !v1.Valid || v1.Digest != legatoV1Digest {
		t.Fatalf("legato-v1 = %+v", v1)
	}
	strict := presetNamed(t, list, "strict")
	if strict.Source != ReviewPresetFromConfig || !strict.Valid || strict.Description != "firmer" || strict.Extends != "legato-v1" {
		t.Fatalf("strict = %+v", strict)
	}
	mine := presetNamed(t, list, "mine")
	if mine.Source != ReviewPresetSaved || !mine.Valid {
		t.Fatalf("mine = %+v", mine)
	}
}

func TestAPresetExtendingLegatoV1AndChangingNothingHasItsStagesAndADigestOfItsOwn(t *testing.T) {
	t.Parallel()
	cfg := presetConfig(t, "review_passes:\n  presets: [{name: same, extends: legato-v1}]\n", nil)
	list := ReviewPresetsOf(cfg, BuiltinReviewModules())
	v1, same := presetNamed(t, list, "legato-v1"), presetNamed(t, list, "same")
	if !same.Valid {
		t.Fatalf("same = %+v", same)
	}
	for _, stage := range ReviewStages {
		if a, b := moduleNames(v1.Preset.Modules(stage)), moduleNames(same.Preset.Modules(stage)); !slices.Equal(a, b) {
			t.Errorf("stage %s: same has %v, legato-v1 %v", stage, b, a)
		}
	}
	if same.Digest == "" || same.Digest == v1.Digest {
		t.Fatalf("digest = %q, legato-v1's %q", same.Digest, v1.Digest)
	}
}

func TestExtendsReplacesTheWholeStagesAPresetGives(t *testing.T) {
	t.Parallel()
	cfg := presetConfig(t, `review_passes:
  presets:
    - name: fewer-rules
      extends: legato-v1
      stages:
        rules: [shape, placement]
        prompt: [header]
    - name: no-skip
      extends: fewer-rules
      stages:
        skip: []
`, nil)
	e := presetNamed(t, ReviewPresetsOf(cfg, BuiltinReviewModules()), "no-skip")
	if !e.Valid {
		t.Fatalf("no-skip = %+v", e)
	}
	p := e.Preset
	checks := map[ReviewStage][]string{
		ReviewSubmissionRulesStage: {"shape", "placement"},
		ReviewPromptSectionsStage:  {"header"},
		ReviewSkipStage:            {},
		ReviewBaselineStage:        {"last-posted-pass"},
		ReviewPublisherStage:       {"github"},
	}
	for stage, want := range checks {
		if got := moduleNames(p.Modules(stage)); !slices.Equal(got, want) {
			t.Errorf("stage %s = %v, want %v", stage, got, want)
		}
	}
}

// presetTestModules is the built-in registry with a module that requires
// one no preset holds and one that conflicts with legato-v1's skip.
func presetTestModules(t *testing.T) *ReviewModuleRegistry {
	t.Helper()
	r := BuiltinReviewModules()
	mustRegisterReviewModule(t, r, ReviewModule{Stage: ReviewWideningStage, Name: "needy", Version: 1,
		Requires: []ReviewModuleRef{{Stage: ReviewBaselineStage, Name: "elsewhere"}}})
	mustRegisterReviewModule(t, r, ReviewModule{Stage: ReviewFileAnnotatorsStage, Name: "rival", Version: 1,
		Conflicts: []ReviewModuleRef{{Stage: ReviewSkipStage, Name: "rebase-carry"}}})
	return r
}

func TestAnInvalidPresetIsListedWithItsReason(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, stages, extends, reason string
	}{
		{"a single stage with no module", "{publisher: []}", "legato-v1", "review stage publisher takes exactly one module, not 0"},
		{"a single stage with two modules", "{runner: [agent, agent]}", "legato-v1", "review stage reviewer-runner takes exactly one module, not 2"},
		{"no stages and nothing extended", "{}", "", "takes exactly one module, not 0"},
		{"an unknown module", "{rules: [shape, nope]}", "legato-v1", `review stage submission-rules has no module "nope"`},
		{"an unknown option", "{publisher: {module: github, options: {draft: true}}}", "legato-v1", `unknown option "draft"`},
		{"an unmet requires", "{widening: [needy]}", "legato-v1", "requires baseline/elsewhere"},
		{"two modules that conflict", "{annotators: [rival]}", "legato-v1", "conflicts with skip/rebase-carry"},
		{"an unknown preset extended", "{}", "scoped+later", `extends "scoped+later", which is no review preset`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			file := "review_passes:\n  presets:\n    - name: bad\n      stages: " + tc.stages + "\n"
			if tc.extends != "" {
				file += "      extends: " + tc.extends + "\n"
			}
			e := presetNamed(t, ReviewPresetsOf(presetConfig(t, file, nil), presetTestModules(t)), "bad")
			if e.Valid || e.Digest != "" || !strings.Contains(e.Reason, tc.reason) {
				t.Fatalf("bad = %+v, want invalid with reason containing %q", e, tc.reason)
			}
			if e.Source != ReviewPresetFromConfig {
				t.Fatalf("source = %q", e.Source)
			}
		})
	}
}

func TestAPresetIsValidWhenItReplacesTheStageItsParentGotWrong(t *testing.T) {
	t.Parallel()
	cfg := presetConfig(t, `review_passes:
  presets:
    - {name: broken, extends: legato-v1, stages: {publisher: []}}
    - {name: mended, extends: broken, stages: {publisher: [github]}}
`, nil)
	list := ReviewPresetsOf(cfg, BuiltinReviewModules())
	if presetNamed(t, list, "broken").Valid {
		t.Fatal("broken is valid")
	}
	if e := presetNamed(t, list, "mended"); !e.Valid {
		t.Fatalf("mended = %+v", e)
	}
}

func TestResolvingAPresetByName(t *testing.T) {
	t.Parallel()
	cfg := presetConfig(t, `review_passes:
  preset: Strict
  presets:
    - {name: strict, extends: legato-v1, stages: {rules: [shape]}}
    - {name: broken, extends: legato-v1, stages: {publisher: []}}
`, nil)
	reg := BuiltinReviewModules()
	got, err := ResolveReviewPresetIn(cfg, reg, "")
	if err != nil || got.Name != "strict" {
		t.Fatalf("the default = %q, %v; want strict", got.Name, err)
	}
	if got, err := ResolveReviewPresetIn(cfg, reg, "LEGATO-V1"); err != nil || got.Digest() != legatoV1Digest {
		t.Fatalf("legato-v1 = %q, %v", got.Digest(), err)
	}
	if _, err := ResolveReviewPresetIn(cfg, reg, "scoped+later"); !errors.Is(err, ErrReviewPresetNotFound) {
		t.Fatalf("scoped+later: err = %v, want ErrReviewPresetNotFound", err)
	}
	_, err = ResolveReviewPresetIn(cfg, reg, "broken")
	if !errors.Is(err, ErrReviewPresetInvalid) || !strings.Contains(err.Error(), "takes exactly one module") {
		t.Fatalf("broken: err = %v, want ErrReviewPresetInvalid with its reason", err)
	}
}

func TestTheDefaultPresetMustBeKnownAndValid(t *testing.T) {
	t.Parallel()
	reg := BuiltinReviewModules()
	presets := "  presets: [{name: broken, extends: legato-v1, stages: {publisher: []}}]\n"
	for file, want := range map[string]string{
		"":                                   "",
		"review_passes:\n  preset: scoped\n": "",
		"review_passes:\n  preset: scoped+later\n":     `review_passes.preset: review preset "scoped+later": no such review preset`,
		"review_passes:\n  preset: broken\n" + presets: `review_passes.preset: review preset "broken"`,
	} {
		err := CheckDefaultReviewPreset(presetConfig(t, file, nil), reg)
		if want == "" && err != nil {
			t.Errorf("%q: err = %v", file, err)
		}
		if want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%q: err = %v, want %q", file, err, want)
		}
	}
}

func TestSavingAReviewPreset(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	file := "review_passes:\n  presets: [{name: strict, extends: legato-v1, stages: {rules: [shape]}}]\n"
	settings := NewSettingsService(db, func() (*config.Config, error) { return config.LoadBytes([]byte(file)) })
	catalog := NewReviewPresetCatalog(settings)
	ctx := context.Background()

	err := catalog.Save(ctx, config.ReviewPreset{Name: "mine", Extends: "strict", Description: "mine",
		Stages: map[string]config.ReviewStage{"prompt": {{Module: "header"}}}}, "test")
	if err != nil {
		t.Fatal(err)
	}
	list, err := catalog.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mine := presetNamed(t, list, "mine")
	if mine.Source != ReviewPresetSaved || !mine.Valid || !slices.Equal(moduleNames(mine.Preset.Modules(ReviewPromptSectionsStage)), []string{"header"}) ||
		!slices.Equal(moduleNames(mine.Preset.Modules(ReviewSubmissionRulesStage)), []string{"shape"}) {
		t.Fatalf("mine = %+v", mine)
	}
	if got, err := catalog.Resolve(ctx, "mine"); err != nil || got.Digest() != mine.Digest {
		t.Fatalf("Resolve(mine) = %q, %v", got.Digest(), err)
	}

	err = catalog.Save(ctx, config.ReviewPreset{Name: "bad", Extends: "legato-v1",
		Stages: map[string]config.ReviewStage{"publisher": {}}}, "test")
	if err == nil || !strings.Contains(err.Error(), "takes exactly one module") {
		t.Fatalf("an invalid preset saved: err = %v", err)
	}
	err = catalog.Save(ctx, config.ReviewPreset{Name: "lost", Extends: "nowhere"}, "test")
	if err == nil || !strings.Contains(err.Error(), "no review preset") {
		t.Fatalf("an unknown extends saved: err = %v", err)
	}
	if err := catalog.Save(ctx, config.ReviewPreset{Name: "STRICT", Extends: "legato-v1"}, "test"); !errors.Is(err, config.ErrEntryPinned) {
		t.Fatalf("config.yaml's preset saved over: err = %v", err)
	}
	if list, _ := catalog.List(ctx); len(list) != 7 {
		t.Fatalf("a refused preset was kept: %+v", list)
	}
}
