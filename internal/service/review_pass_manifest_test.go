package service

import (
	"context"
	"reflect"
	"testing"
)

func TestTheManifestNamesTheModuleVersionsThatChangedSinceTheBaseline(t *testing.T) {
	t.Parallel()
	base := ReviewPassManifest{Digest: "sha256:old", Modules: []ReviewManifestModule{
		{Stage: "baseline", Module: "last-posted-pass", Version: 1},
		{Stage: "widening", Module: "base-moved", Version: 1},
		{Stage: "publisher", Module: "github", Version: 1},
	}}
	cur := ReviewPassManifest{Digest: "sha256:new", Modules: []ReviewManifestModule{
		{Stage: "baseline", Module: "last-posted-pass", Version: 2},
		{Stage: "file-annotators", Module: "size", Version: 1},
		{Stage: "publisher", Module: "github", Version: 1},
	}}
	got := presetChange(cur, "sha256:old", &base)
	want := &ReviewManifestPresetChange{From: "sha256:old", Modules: []ReviewManifestModuleChange{
		{Stage: "baseline", Module: "last-posted-pass", From: 1, To: 2},
		{Stage: "widening", Module: "base-moved", From: 1, To: 0},
		{Stage: "file-annotators", Module: "size", From: 0, To: 1},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("change = %+v, want %+v", got, want)
	}
	if got := presetChange(cur, "sha256:new", &base); got != nil {
		t.Fatalf("the same digest changed: %+v", got)
	}
	// A baseline with no manifest names only the digest it had.
	if got := presetChange(cur, "sha256:old", nil); got == nil || got.From != "sha256:old" || got.Modules != nil {
		t.Fatalf("change from a pass with no manifest = %+v", got)
	}
}

func TestTheManifestNamesEachPresetsModules(t *testing.T) {
	t.Parallel()
	m := newPassManifest(legatoV1(t))
	if m.Preset != ReviewPresetLegatoV1 || m.Digest != legatoV1(t).Digest() {
		t.Fatalf("manifest = %+v", m)
	}
	found := false
	for _, mod := range m.Modules {
		if mod == (ReviewManifestModule{Stage: string(ReviewBaselineStage), Module: "last-posted-pass", Version: 1}) {
			found = true
		}
	}
	if !found || m.Modules[0].Stage != string(ReviewStages[0]) {
		t.Fatalf("modules = %+v", m.Modules)
	}
}

// widenFor is a Widening module that widens with its reason.
type widenFor string

func (w widenFor) Widen(context.Context, ReviewWideningInput) (ReviewWidening, error) {
	return ReviewWidening{Full: w != "", Reason: string(w)}, nil
}

func TestEachWideningReasonIsKeptWithItsModule(t *testing.T) {
	t.Parallel()
	r := registryWith(t, ReviewWideningStage, "", nil)
	for name, impl := range map[string]widenFor{"a": "the base moved", "b": "", "c": "the config changed"} {
		if err := r.Register(ReviewModule{Stage: ReviewWideningStage, Name: name, Version: 1, Impl: impl}); err != nil {
			t.Fatal(err)
		}
	}
	spec := LegatoV1ReviewPreset()
	spec.Stages[ReviewWideningStage] = []ReviewModuleChoice{{Module: "a"}, {Module: "b"}, {Module: "c"}}
	preset, err := r.Resolve(spec)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := planReviewPass(context.Background(), preset, ReviewWideningInput{ReviewStageInput: ReviewStageInput{Layers: twoLayers}, Baseline: ReviewBaseline{Pass: 1}})
	if err != nil {
		t.Fatal(err)
	}
	want := []ReviewManifestReason{{Module: "a", Reason: "the base moved"}, {Module: "c", Reason: "the config changed"}}
	if !plan.Widening.Full || !reflect.DeepEqual(plan.WideningReasons, want) {
		t.Fatalf("widening %+v reasons %+v", plan.Widening, plan.WideningReasons)
	}
}

func TestTheFindingsAPostProcessorLeftOutAreDropped(t *testing.T) {
	t.Parallel()
	before := []SubmittedFinding{{PR: 7, Title: "Kept"}, {PR: 7, Title: "Gone"}, {PR: 8, Title: "Kept"}}
	after := []SubmittedFinding{{PR: 7, Title: "Kept", Severity: "nit"}, {PR: 8, Title: "Kept"}}
	got := droppedFindings("dedupe", before, after)
	want := []ReviewManifestDrop{{Module: "dedupe", Finding: "#7: Gone"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("dropped = %+v, want %+v", got, want)
	}
}
