package service

import (
	"slices"
	"testing"

	"github.com/cpave3/legato/config"
)

// LEG-1102: three built-in presets, each scoped with one change, so the
// repository's review eval can tell what each module does on its own.

// The digests of the scoped variants. Like scoped's they never change: a
// change to one must be a new preset (or version) instead.
const (
	scopedFingerprintsDigest = "sha256:efce943c705c959b3aefabe9966ccb24faeabd6ebf685470795e5105ffdeea27"
	scopedGroupsDigest       = "sha256:db03ce33f69a88ef7f3450ed9ba7c8b3dc40e92fc081e4b959bb0be3923483f0"
	scopedNitsDigest         = "sha256:46f8ff4cc45f37453bfb786f840d6cbb0e50730915d1b6a545080cddb702abf3"
)

func TestEachScopedVariantIsScopedWithOneStageChanged(t *testing.T) {
	t.Parallel()
	base := scoped(t)
	cases := []struct {
		name, digest string
		stage        ReviewStage
		modules      []string
	}{
		{"scoped+fingerprints", scopedFingerprintsDigest, ReviewBaselineStage, []string{"fingerprints"}},
		{"scoped+groups", scopedGroupsDigest, ReviewPartitionStage, []string{"directory-groups"}},
		{"scoped+nits", scopedNitsDigest, ReviewFindingPostProcessorsStage, []string{"repeat-nit", "coverage-line"}},
	}
	list := ReviewPresetsOf(&config.Config{}, BuiltinReviewModules())
	for _, tc := range cases {
		e := presetNamed(t, list, tc.name)
		if e.Source != ReviewPresetBuiltin || !e.Valid || e.Extends != ReviewPresetScoped || e.Description == "" {
			t.Fatalf("%s = %s valid %v extends %q %q (%s)", tc.name, e.Source, e.Valid, e.Extends, e.Description, e.Reason)
		}
		if e.Digest != tc.digest {
			t.Errorf("%s digest = %s, want %s", tc.name, e.Digest, tc.digest)
		}
		for _, stage := range ReviewStages {
			want := stageNames(base, stage)
			if stage == tc.stage {
				want = tc.modules
			}
			if got := stageNames(e.Preset, stage); !slices.Equal(got, want) {
				t.Errorf("%s %s = %v, want %v", tc.name, stage, got, want)
			}
		}
		if p, err := ResolveReviewPresetIn(&config.Config{}, BuiltinReviewModules(), tc.name); err != nil || p.Digest() != tc.digest {
			t.Errorf("resolve %s: %s, %v", tc.name, p.Digest(), err)
		}
	}
}

// Nothing else changes: the catalog lists the five built-ins in order,
// legato-v1 stays the default, scoped keeps its digest.
func TestTheScopedVariantsChangeNeitherTheDefaultNorScoped(t *testing.T) {
	t.Parallel()
	list := ReviewPresetsOf(&config.Config{}, BuiltinReviewModules())
	var names []string
	for _, e := range list {
		names = append(names, e.Name)
	}
	if want := []string{"legato-v1", "scoped", "scoped+fingerprints", "scoped+groups", "scoped+nits"}; !slices.Equal(names, want) {
		t.Fatalf("built-ins = %v, want %v", names, want)
	}
	if want := config.BuiltinReviewPresetNames(); !slices.Equal(names, want) {
		t.Fatalf("built-ins %v differ from config's reserved names %v", names, want)
	}
	if list[0].Digest != legatoV1Digest || list[1].Digest != scopedDigest || config.DefaultReviewPreset != ReviewPresetLegatoV1 {
		t.Fatalf("legato-v1 %s, scoped %s, default %s", list[0].Digest, list[1].Digest, config.DefaultReviewPreset)
	}
	if _, deflt := ReviewPresetAdvertOf(&config.Config{}, BuiltinReviewModules()); deflt != ReviewPresetLegatoV1 {
		t.Fatalf("default = %s", deflt)
	}
}
