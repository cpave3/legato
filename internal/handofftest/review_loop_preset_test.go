package handofftest

import (
	"context"
	"errors"
	"maps"
	"strings"
	"sync"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// presetConfig is review_passes as Settings may change it while loops run:
// the presets and the default, read at each Resolve.
type presetConfig struct {
	mu  sync.Mutex
	cfg config.Config
}

func newPresetConfig(presets ...config.ReviewPreset) *presetConfig {
	c := &presetConfig{}
	c.cfg.ReviewPasses.Presets = presets
	return c
}

func (c *presetConfig) set(f func(rp *config.ReviewPassesConfig)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f(&c.cfg.ReviewPasses)
}

func (c *presetConfig) resolve(_ context.Context, name string) (service.ResolvedReviewPreset, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return service.ResolveReviewPresetIn(&c.cfg, service.BuiltinReviewModules(), name)
}

// strictPreset extends legato-v1 and changes nothing: legato-v1's modules
// under a name, and so a digest, of its own.
var strictPreset = config.ReviewPreset{Name: "strict", Extends: "legato-v1"}

func wantResolved(t *testing.T, c *presetConfig, name string) service.ResolvedReviewPreset {
	t.Helper()
	p, err := c.resolve(context.Background(), name)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func frozenOf(t *testing.T, r reviewRun, view *store.WorkflowRunView) store.ReviewLoopPreset {
	t.Helper()
	got, ok := r.loopRecord(t, view).FrozenPreset()
	if !ok {
		t.Fatal("the loop froze no preset")
	}
	return got
}

func TestALoopOpenedWithAPresetFreezesItAndKeepsItWhenThePresetChanges(t *testing.T) {
	t.Parallel()
	presets := newPresetConfig(strictPreset)
	want := wantResolved(t, presets, "strict")
	r := newReviewRun(t, ReviewPassOptions{Presets: presets.resolve})
	view := r.startLoop(t, map[string]string{"repo": "acme/widget", "pr_number": "12", "preset": "strict"})
	got := frozenOf(t, r, view)
	if got.Name != "strict" || got.Digest != want.Digest() || got.Resolved != string(want.Canonical()) {
		t.Fatalf("froze %+v, want strict at %s", got, want.Digest())
	}

	// Edited to something that cannot be used, then deleted: the open
	// loop runs what it froze.
	presets.set(func(rp *config.ReviewPassesConfig) {
		rp.Presets = []config.ReviewPreset{{Name: "strict", Extends: "nothing-there"}}
	})
	presets.set(func(rp *config.ReviewPassesConfig) { rp.Presets = nil })
	r.tick()
	if loop := r.loopPhase(t, view.Run.TaskID); loop.Phase != service.ReviewPhaseReviewing {
		t.Fatalf("loop %s: %s", loop.Phase, loop.Reason)
	}
	pass, err := r.worker.Store.GetReviewLoopPass(context.Background(), r.loopRecord(t, view).ID, 1)
	if err != nil || pass.PresetDigest == nil || *pass.PresetDigest != want.Digest() {
		t.Fatalf("pass 1 = %+v, %v; want strict's digest %s", pass, err, want.Digest())
	}
	if again := frozenOf(t, r, view); again != got {
		t.Fatalf("the loop's preset changed: %+v", again)
	}
}

func TestALoopOpenedWithNoPresetFreezesTheDefault(t *testing.T) {
	t.Parallel()
	presets := newPresetConfig(strictPreset)
	presets.set(func(rp *config.ReviewPassesConfig) { rp.Preset = "strict" })
	r := newReviewRun(t, ReviewPassOptions{Presets: presets.resolve})
	view := r.startLoop(t, pr12)
	if got := frozenOf(t, r, view); got.Name != "strict" || got.Digest != wantResolved(t, presets, "strict").Digest() {
		t.Fatalf("froze %+v, want the default, strict", got)
	}
}

func TestAnUnknownOrInvalidPresetFailsTheOpenStepWithItsReason(t *testing.T) {
	t.Parallel()
	broken := config.ReviewPreset{Name: "broken", Extends: "legato-v1", Stages: map[string]config.ReviewStage{"publisher": {{Module: "carrier-pigeon"}}}}
	for _, tc := range []struct {
		name, preset, deflt, code, reason string
	}{
		{"an unknown name", "nope", "", service.ReviewRefusalUnknownPreset, `"nope"`},
		{"an invalid preset", "broken", "", service.ReviewRefusalInvalidPreset, "carrier-pigeon"},
		{"an unknown default", "", "gone", service.ReviewRefusalUnknownPreset, `review_passes.preset: review preset "gone"`},
		{"an invalid default", "", "broken", service.ReviewRefusalInvalidPreset, "carrier-pigeon"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			presets := newPresetConfig(broken)
			presets.set(func(rp *config.ReviewPassesConfig) { rp.Preset = tc.deflt })
			r := newReviewRun(t, ReviewPassOptions{Presets: presets.resolve})
			view := r.startLoop(t, map[string]string{"repo": "acme/widget", "pr_number": "12", "preset": tc.preset})
			open := stepOf(t, view, "open")
			if view.Run.Status != "failed" || open.ErrorCode != tc.code || !strings.Contains(open.Error, tc.reason) {
				t.Fatalf("run %q, open %q %q: %s", view.Run.Status, open.Status, open.ErrorCode, open.Error)
			}
			if held, _ := r.worker.Store.ActiveReviewLoop(context.Background(), "acme/widget", 12); held != nil {
				t.Fatalf("a refused open holds #12: %s", held.ID)
			}
		})
	}
}

func TestAFrozenModuleThisLegatoLacksMakesThePassStuckAndAnotherPassStaysRefused(t *testing.T) {
	t.Parallel()
	// A preset frozen by a Legato with a module this one lacks.
	elsewhere := service.BuiltinReviewModules()
	if err := elsewhere.Register(service.ReviewModule{Stage: service.ReviewFileAnnotatorsStage, Name: "gone", Version: 1}); err != nil {
		t.Fatal(err)
	}
	v1 := service.LegatoV1ReviewPreset()
	stages := maps.Clone(v1.Stages)
	stages[service.ReviewFileAnnotatorsStage] = append(stages[service.ReviewFileAnnotatorsStage], service.ReviewModuleChoice{Module: "gone"})
	withGone, err := elsewhere.Resolve(service.ReviewPreset{Name: "with-gone", Version: 1, Stages: stages})
	if err != nil {
		t.Fatal(err)
	}
	resolve := func(context.Context, string) (service.ResolvedReviewPreset, error) { return withGone, nil }
	r := newReviewRun(t, ReviewPassOptions{Presets: resolve})
	view := r.startLoop(t, pr12)
	if got := frozenOf(t, r, view); got.Name != "with-gone" {
		t.Fatalf("froze %+v", got)
	}

	r.tick()
	loop := r.loopPhase(t, view.Run.TaskID)
	if loop.Phase != service.ReviewPhaseStuck || !strings.Contains(loop.Reason, "file-annotators/gone") {
		t.Fatalf("loop %s: %q", loop.Phase, loop.Reason)
	}
	if r.reviewer(t, view.Run.TaskID) {
		t.Fatal("a reviewer started")
	}
	err = r.worker.Reviews.AnotherPass(context.Background(), view.Run.TaskID)
	if err == nil || !strings.Contains(err.Error(), "file-annotators/gone") {
		t.Fatalf("Run another pass: %v", err)
	}
	if errors.Is(err, service.ErrReviewNotStuck) {
		t.Fatalf("refused as not stuck: %v", err)
	}
	if loop := r.loopPhase(t, view.Run.TaskID); loop.Phase != service.ReviewPhaseStuck {
		t.Fatalf("loop %s after Run another pass", loop.Phase)
	}
}
