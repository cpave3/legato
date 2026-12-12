package service

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// LEG-1085: the built-in scoped preset, legato-v1 with the File
// annotators, the Widening modules, the scope Prompt sections and
// coverage-line.

// scopedDigest is scoped's digest. Like legato-v1's it never changes: a
// change to scoped must be a new preset (or version) instead.
const scopedDigest = "sha256:1fcf65c35c5181a672f3aae857add488a1a0be58e61d55d04dc38614e620d898"

func scoped(t *testing.T) ResolvedReviewPreset {
	t.Helper()
	p, err := BuiltinReviewModules().Resolve(ScopedReviewPreset())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func stageNames(p ResolvedReviewPreset, stage ReviewStage) []string {
	out := []string{}
	for _, m := range p.Modules(stage) {
		out = append(out, m.Name)
	}
	return out
}

func TestTheBuiltInScopedPresetIsLegatoV1WithTheScopeModules(t *testing.T) {
	t.Parallel()
	got, v1 := scoped(t), legatoV1(t)
	if got.Name != ReviewPresetScoped || got.Digest() != scopedDigest {
		t.Fatalf("scoped = %s %s, want %s", got.Name, got.Digest(), scopedDigest)
	}
	want := map[ReviewStage][]string{
		ReviewWideningStage:       {"config-fingerprint", "base-moved"},
		ReviewFileAnnotatorsStage: {"skim-builtin", "gitattributes", "path-risk", "size"},
		ReviewPromptSectionsStage: {"header", "role", "checkout", "pull-requests", "scope-manifest", "size-tier", "task",
			"since-last-pass", "rebase", "blocking-bar", "what-to-do", "unable"},
		ReviewFindingPostProcessorsStage: {"coverage-line"},
	}
	for _, stage := range ReviewStages {
		w, changed := want[stage]
		if !changed {
			w = stageNames(v1, stage)
		}
		if g := stageNames(got, stage); !slices.Equal(g, w) {
			t.Errorf("%s = %v, want %v", stage, g, w)
		}
	}
	// It is a new preset: legato-v1 is unchanged and stays the default.
	if v1.Digest() != legatoV1Digest || config.DefaultReviewPreset != ReviewPresetLegatoV1 {
		t.Fatalf("legato-v1 changed: %s, default %s", v1.Digest(), config.DefaultReviewPreset)
	}
}

func TestTheCatalogListsScopedAfterLegatoV1(t *testing.T) {
	t.Parallel()
	list := ReviewPresetsOf(&config.Config{}, BuiltinReviewModules())
	if len(list) != 2 || list[0].Name != ReviewPresetLegatoV1 || list[1].Name != ReviewPresetScoped {
		t.Fatalf("built-ins = %+v", list)
	}
	s := list[1]
	if s.Source != ReviewPresetBuiltin || !s.Valid || s.Digest != scopedDigest || s.Extends != ReviewPresetLegatoV1 || s.Description == "" {
		t.Fatalf("scoped = %s %v %s %s %q", s.Source, s.Valid, s.Digest, s.Extends, s.Description)
	}
	if list[0].Description == "" || list[0].Extends != "" {
		t.Fatalf("legato-v1 = %+v", list[0])
	}
	// A loop may open with it, by name, and a configuration may make it
	// the default.
	if p, err := ResolveReviewPresetIn(&config.Config{}, BuiltinReviewModules(), "scoped"); err != nil || p.Digest() != scopedDigest {
		t.Fatalf("resolve scoped: %v", err)
	}
	cfg := &config.Config{}
	cfg.ReviewPasses.Preset = "scoped"
	if err := CheckDefaultReviewPreset(cfg, BuiltinReviewModules()); err != nil {
		t.Fatal(err)
	}
	adverts, deflt := ReviewPresetAdvertOf(&config.Config{}, BuiltinReviewModules())
	if len(adverts) != 2 || adverts[1].Name != ReviewPresetScoped || adverts[1].Digest != scopedDigest || deflt != ReviewPresetLegatoV1 {
		t.Fatalf("advert = %+v, %s", adverts, deflt)
	}
}

func TestALoopFrozenOnScopedThawsToScoped(t *testing.T) {
	t.Parallel()
	l := &store.ReviewLoop{}
	l.FreezePreset(frozenReviewPreset(scoped(t)))
	got, err := presetOfLoop(l, BuiltinReviewModules())
	if err != nil || got.Digest() != scopedDigest {
		t.Fatalf("thawed %s, %v", got.Digest(), err)
	}
}

// The ticket's fixture: a lockfile, a generated file, a migration and a
// deleted test (newAnnotatorRepo), at pass 2 since pass 1 with nothing in
// the reviewer's configuration or the layer's base changed. scoped gives
// exactly the golden manifest, and the same bytes on a second run.
func TestScopedGivesTheGoldenManifestForTheFixture(t *testing.T) {
	t.Parallel()
	r := newAnnotatorRepo(t)
	s := &ReviewPassService{db: storetest.New(t)}
	fp := ReviewConfigFingerprint{PresetDigest: scopedDigest, Agent: "claude-code"}
	run := func() string {
		files := r.input()
		widen := ReviewWideningInput{ReviewStageInput: files.ReviewStageInput, Baseline: files.Baseline, BaselineLayers: files.BaselineLayers,
			Fingerprint: fp, BaselineFingerprint: &fp}
		widen.BaselineLayers[0].Base = "main"
		plan, err := planReviewPass(context.Background(), scoped(t), widen)
		if err != nil {
			t.Fatal(err)
		}
		m := s.startManifest(context.Background(), scoped(t), "loop-1", passSkip{Module: "rebase-carry"}, plan)
		out, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		return string(out) + "\n"
	}
	first := run()
	if second := run(); second != first {
		t.Fatalf("two runs differ:\n%s\n%s", first, second)
	}
	assertComposeGolden(t, "manifest-scoped-fixture", first)
}
