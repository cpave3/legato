package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// passGivenFixture is a run's loop frozen with a preset, with two passes:
// the first under digest one, the second under digest two after a module's
// version rose, each with its manifest and prompt (LEG-1076).
func passGivenFixture(t *testing.T) (*shippingFixture, string) {
	t.Helper()
	f := newShippingFixture(t)
	f.task("card")
	f.run("wr-1", "card", "")
	f.exec(`UPDATE workflow_runs SET status = 'running' WHERE id = ?`, "wr-1")
	rec := store.ReviewLoop{RunID: "wr-1", HostTask: "own-wr-1", LinkedTask: "card"}
	rec.FreezePreset(store.ReviewLoopPreset{Name: "careful", Digest: "sha256:two", Resolved: "{}"})
	loop := f.loop(rec, store.ReviewLoopPR{Number: 7})
	f.status(7, "open", "sha", f.now)
	one := `{"preset":"careful","digest":"sha256:one","modules":[{"stage":"baseline","module":"last-posted-pass","version":1}]}`
	two := `{"preset":"careful","digest":"sha256:two","modules":[{"stage":"baseline","module":"last-posted-pass","version":2}],` +
		`"preset_changed":{"from":"sha256:one","modules":[{"stage":"baseline","module":"last-posted-pass","from":1,"to":2}]}}`
	f.exec(`INSERT INTO review_loop_passes (loop_id, pass, state, verdict, preset_digest, baseline_pass, manifest, prompt, started_at) VALUES (?, 1, 'posted', 'changes', 'sha256:one', 0, ?, 'Review pass 1.', '2026-11-30T05:01:00Z')`, loop, one)
	f.exec(`INSERT INTO review_loop_passes (loop_id, pass, state, preset_digest, baseline_pass, manifest, prompt, started_at) VALUES (?, 2, 'reviewing', 'sha256:two', 1, ?, 'Review pass 2.', '2026-11-30T05:02:00Z')`, loop, two)
	return f, loop
}

// The Shipping page shows the loop's preset, and each pass its digest, with
// the module versions that changed since its baseline pass.
func TestShippingShowsTheLoopsPresetAndEachPassesDigest(t *testing.T) {
	t.Parallel()
	f, loop := passGivenFixture(t)
	got := f.shipping()[loop]
	if got.Preset != "careful" || got.PresetDigest != "sha256:two" {
		t.Fatalf("preset %q %q", got.Preset, got.PresetDigest)
	}
	if len(got.Passes) != 2 {
		t.Fatalf("passes %+v", got.Passes)
	}
	first, second := got.Passes[0], got.Passes[1]
	if first.Digest != "sha256:one" || first.PresetChanged != nil || !first.Given {
		t.Errorf("pass 1: %+v", first)
	}
	change := second.PresetChanged
	if second.Digest != "sha256:two" || !second.Given || change == nil || change.From != "sha256:one" ||
		len(change.Modules) != 1 || change.Modules[0] != (ReviewManifestModuleChange{Stage: "baseline", Module: "last-posted-pass", From: 1, To: 2}) {
		t.Errorf("pass 2: %+v, change %+v", second, change)
	}
}

// A pass from before manifests has no manifest to open; its digest, when
// recorded, still differs from its baseline's by a mark that names no
// module.
func TestAPassWithoutAManifestIsMarkedByItsDigestAlone(t *testing.T) {
	t.Parallel()
	f, loop := passGivenFixture(t)
	f.exec(`UPDATE review_loop_passes SET manifest = NULL, prompt = NULL WHERE loop_id = ?`, loop)
	got := f.shipping()[loop].Passes
	if got[0].Given || got[0].PresetChanged != nil || got[0].Digest != "sha256:one" {
		t.Errorf("pass 1: %+v", got[0])
	}
	if got[1].Given || got[1].PresetChanged == nil || got[1].PresetChanged.From != "sha256:one" || got[1].PresetChanged.Modules != nil {
		t.Errorf("pass 2: %+v", got[1])
	}
}

// A loop from before review presets reads as legato-v1, with no digest: it
// may never have run under today's, and a digest is never invented.
func TestALoopFromBeforePresetsShowsLegatoV1WithNoDigest(t *testing.T) {
	t.Parallel()
	f, loop := passGivenFixture(t)
	f.exec(`UPDATE review_loops SET preset = NULL, preset_digest = NULL, preset_resolved = NULL WHERE id = ?`, loop)
	got := f.shipping()[loop]
	if got.Preset != ReviewPresetLegatoV1 || got.PresetDigest != "" {
		t.Errorf("shipping: preset %q %q", got.Preset, got.PresetDigest)
	}
	d, ok := f.caller.details(context.Background(), "own-wr-1").(ReviewRunDetails)
	if !ok || d.Preset != ReviewPresetLegatoV1 || d.PresetDigest != "" {
		t.Errorf("run page: preset %q %q", d.Preset, d.PresetDigest)
	}
}

// The run page names the loop's preset and lists its passes with what each
// was given.
func TestTheRunPageShowsThePresetAndEachPass(t *testing.T) {
	t.Parallel()
	f, _ := passGivenFixture(t)
	d, ok := f.caller.details(context.Background(), "own-wr-1").(ReviewRunDetails)
	if !ok {
		t.Fatal("no details")
	}
	if d.Preset != "careful" || d.PresetDigest != "sha256:two" || len(d.Passes) != 2 || d.Passes[1].PresetChanged == nil || !d.Passes[0].Given {
		t.Errorf("details %+v", d)
	}
}

// A pass's manifest and prompt are read back as recorded.
func TestAPassGivesItsManifestAndPrompt(t *testing.T) {
	t.Parallel()
	f, loop := passGivenFixture(t)
	lookup := NewReviewLoopLookup(f.db)
	got, err := lookup.PassGiven(context.Background(), loop, 2)
	if err != nil {
		t.Fatal(err)
	}
	if got.LoopID != loop || got.Pass != 2 || got.State != "reviewing" || got.Preset != "careful" || got.Digest != "sha256:two" || got.BaselinePass != 1 {
		t.Errorf("pass %+v", got)
	}
	if got.Prompt == nil || *got.Prompt != "Review pass 2." {
		t.Errorf("prompt %v", got.Prompt)
	}
	var m ReviewPassManifest
	if err := json.Unmarshal(got.Manifest, &m); err != nil || m.PresetChanged == nil || m.PresetChanged.From != "sha256:one" {
		t.Errorf("manifest %s: %v", got.Manifest, err)
	}

	if _, err := lookup.PassGiven(context.Background(), loop, 3); !errors.Is(err, ErrReviewPassNotFound) {
		t.Errorf("pass 3: %v", err)
	}
	if _, err := lookup.PassGiven(context.Background(), "rl-none", 1); !errors.Is(err, ErrReviewPassNotFound) {
		t.Errorf("no loop: %v", err)
	}
	f.exec(`UPDATE review_loop_passes SET manifest = NULL, prompt = NULL WHERE loop_id = ?`, loop)
	got, err = lookup.PassGiven(context.Background(), loop, 1)
	if err != nil || got.Manifest != nil || got.Prompt != nil {
		t.Errorf("a pass from before: %+v, %v", got, err)
	}
}
