package config

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestReviewPresetsLoadWithTheirStagesAndTheDefaultIsLegatoV1(t *testing.T) {
	t.Parallel()
	cfg, err := LoadBytes([]byte(`review_passes:
  presets:
    - name: strict
      extends: legato-v1
      description: legato-v1, reviewed by a stronger rule set
      stages:
        skip: drafts
        rules: [shape, placement, {module: rulings, options: {severity: high}}]
        partition: {module: by-file, options: {max_files: 20}}
        post_processors: []
`))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ReviewPasses.Preset != "legato-v1" {
		t.Errorf("review_passes.preset = %q, want legato-v1", cfg.ReviewPasses.Preset)
	}
	if len(cfg.ReviewPasses.Presets) != 1 {
		t.Fatalf("presets = %+v", cfg.ReviewPasses.Presets)
	}
	p := cfg.ReviewPasses.Presets[0]
	if p.Name != "strict" || p.Extends != "legato-v1" || p.Description != "legato-v1, reviewed by a stronger rule set" {
		t.Errorf("preset = %+v", p)
	}
	want := map[string]ReviewStage{
		"skip": {{Module: "drafts"}},
		"rules": {
			{Module: "shape"}, {Module: "placement"},
			{Module: "rulings", Options: map[string]any{"severity": "high"}},
		},
		"partition":       {{Module: "by-file", Options: map[string]any{"max_files": 20}}},
		"post_processors": {},
	}
	if !reflect.DeepEqual(p.Stages, want) {
		t.Errorf("stages = %#v\nwant     %#v", p.Stages, want)
	}
}

// A preset written back (Settings lists an entry from its yaml) reads the
// same again.
func TestAReviewPresetReadsBackAsItWasWritten(t *testing.T) {
	t.Parallel()
	cfg, err := LoadBytes([]byte(`review_passes:
  presets:
    - name: strict
      stages:
        skip: drafts
        rules: [shape, {module: rulings, options: {severity: high}}]
`))
	if err != nil {
		t.Fatal(err)
	}
	v, ok, err := EntryValue(cfg, "review_passes.presets", "strict")
	if err != nil || !ok {
		t.Fatalf("entry = %v, %v", ok, err)
	}
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	again, err := LoadBytes(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := OverlayEntries(again, map[string]map[string]json.RawMessage{"review_passes.presets": {"strict": raw}}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again.ReviewPasses.Presets, cfg.ReviewPasses.Presets) {
		t.Fatalf("read back %+v\nwant %+v", again.ReviewPasses.Presets, cfg.ReviewPasses.Presets)
	}
}

func TestReviewPresetShapesAreRefusedWithTheirKey(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ yaml, want string }{
		"unknown stage key": {
			"presets: [{name: a, stages: {reviewers: [x]}}]",
			`review_passes.presets[0].stages.reviewers: unknown stage`,
		},
		"missing name": {
			"presets: [{stages: {skip: drafts}}]",
			`review_passes.presets[0].name is required`,
		},
		"reserved legato-v1": {
			"presets: [{name: legato-v1}]",
			`review_passes.presets[0].name "legato-v1" is reserved for a built-in preset`,
		},
		"reserved in another case": {
			"presets: [{name: Scoped+Nits}]",
			`review_passes.presets[0].name "Scoped+Nits" is reserved for a built-in preset`,
		},
		"repeated name": {
			"presets: [{name: a}, {name: A}]",
			`review_passes.presets[1].name "A" is given twice`,
		},
		"extends itself": {
			"presets: [{name: a, extends: a}]",
			`review_passes.presets[0].extends: a extends itself: a → a`,
		},
		"extends loop": {
			"presets: [{name: a, extends: b}, {name: b, extends: c}, {name: c, extends: a}]",
			`review_passes.presets[0].extends: a extends itself: a → b → c → a`,
		},
		"module without a name": {
			"presets: [{name: a, stages: {rules: [{options: {x: 1}}]}}]",
			`review_passes.presets[0].stages.rules[0].module is required`,
		},
		"null module": {
			"presets: [{name: a, stages: {rules: [null]}}]",
			`review_passes.presets[0].stages.rules[0].module is required`,
		},
		"null module field": {
			"presets: [{name: a, stages: {rules: [{module: ~}]}}]",
			`review_passes.presets[0].stages.rules[0]: module must be a name`,
		},
		"number as a module": {
			"presets: [{name: a, stages: {rules: [123]}}]",
			`review_passes.presets[0].stages.rules[0]: want a module name or {module, options}`,
		},
		"number as a module field": {
			"presets: [{name: a, stages: {rules: [{module: 123}]}}]",
			`review_passes.presets[0].stages.rules[0]: module must be a name`,
		},
		"module with an unknown field": {
			"presets: [{name: a, stages: {rules: [{module: x, option: {x: 1}}]}}]",
			`review_passes.presets[0].stages.rules`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := LoadBytes([]byte("review_passes:\n  " + tc.yaml + "\n"))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestOnlyThePhaseOneBuiltinPresetNamesAreReserved(t *testing.T) {
	t.Parallel()
	want := []string{"legato-v1", "scoped", "scoped+fingerprints", "scoped+groups", "scoped+nits"}
	if got := BuiltinReviewPresetNames(); !reflect.DeepEqual(got, want) {
		t.Fatalf("built-in names = %v, want %v", got, want)
	}
	if _, err := LoadBytes([]byte("review_passes:\n  presets: [{name: ocr-style}]\n")); err != nil {
		t.Fatalf("ocr-style is not reserved: %v", err)
	}
}

// A saved preset is checked with the file's: it may extend one, and may
// not close a loop through one.
func TestSavedReviewPresetsAreCheckedWithTheFiles(t *testing.T) {
	t.Parallel()
	load := func() *Config {
		cfg, err := LoadBytes([]byte("review_passes:\n  presets: [{name: base, extends: legato-v1}]\n"))
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	cfg := load()
	err := OverlayEntries(cfg, map[string]map[string]json.RawMessage{"review_passes.presets": {
		"strict": json.RawMessage(`{"extends":"base","stages":{"rules":["shape"]}}`),
		"BASE":   json.RawMessage(`{"extends":"strict"}`),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.ReviewPasses.Presets) != 2 || cfg.ReviewPasses.Presets[1].Name != "strict" {
		t.Fatalf("presets = %+v", cfg.ReviewPasses.Presets)
	}
	if !cfg.PinnedEntry("review_passes.presets", "Base") {
		t.Fatal("the file's preset is not pinned")
	}
	// The file's base extends next, which is saved: a saved next that
	// extends base closes the loop.
	looped, err := LoadBytes([]byte("review_passes:\n  presets: [{name: base, extends: next}]\n"))
	if err != nil {
		t.Fatal(err)
	}
	err = OverlayEntries(looped, map[string]map[string]json.RawMessage{"review_passes.presets": {"next": json.RawMessage(`{"extends":"base"}`)}})
	if err == nil || !strings.Contains(err.Error(), "review_passes.presets[0].extends: base extends itself: base → next → base") {
		t.Errorf("a loop through the file's preset: err = %v", err)
	}
	cfg = load()
	err = OverlayEntries(cfg, map[string]map[string]json.RawMessage{"review_passes.presets": {"odd": json.RawMessage(`{"stages":{"nope":["x"]}}`)}})
	if err == nil || !strings.Contains(err.Error(), "review_passes.presets[1].stages.nope: unknown stage") {
		t.Errorf("a saved unknown stage: err = %v", err)
	}
	cfg = load()
	err = OverlayEntries(cfg, map[string]map[string]json.RawMessage{"review_passes.presets": {"scoped": json.RawMessage(`{}`)}})
	if err == nil || !strings.Contains(err.Error(), "built-in preset") {
		t.Errorf("a saved built-in name: err = %v", err)
	}
}

func TestTheReviewPresetSettingsAreRegistered(t *testing.T) {
	t.Parallel()
	s, ok := LookupSetting("review_passes.preset")
	if !ok || s.Kind != KindString || s.Section != SectionReviewPasses {
		t.Fatalf("review_passes.preset = %+v, %v", s, ok)
	}
	if v, err := SettingValue(Defaults(), "review_passes.preset"); err != nil || v != "legato-v1" {
		t.Fatalf("default = %v, %v", v, err)
	}
	l, ok := LookupEntryList("review_passes.presets")
	if !ok || l.NameField != "name" || l.Ordered {
		t.Fatalf("review_passes.presets = %+v, %v", l, ok)
	}
	cfg := Defaults()
	if err := Overlay(cfg, map[string]json.RawMessage{"review_passes.preset": json.RawMessage(`"  strict "`)}); err != nil {
		t.Fatal(err)
	}
	if cfg.ReviewPasses.Preset != "strict" {
		t.Fatalf("preset = %q", cfg.ReviewPasses.Preset)
	}
	if err := Overlay(cfg, map[string]json.RawMessage{"review_passes.preset": json.RawMessage(`""`)}); err != nil || cfg.ReviewPasses.Preset != "legato-v1" {
		t.Fatalf("an empty preset = %q, %v; want legato-v1", cfg.ReviewPasses.Preset, err)
	}
}
