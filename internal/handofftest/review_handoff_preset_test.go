package handofftest

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/service"
)

// A main names a review preset for a handoff's loop from those the worker
// advertises; only the worker's definition counts, and the worker reports
// what it froze (LEG-1063, LEG-1077).

// presetWorker is review passes on a worker whose presets, default
// included, are those of presets: what its loops resolve and its advert
// offers.
func presetWorker(presets *presetConfig) ReviewPassOptions {
	return ReviewPassOptions{Presets: presets.resolve, AdvertPresets: func() ([]service.ReviewPresetAdvert, string) {
		presets.mu.Lock()
		defer presets.mu.Unlock()
		return service.ReviewPresetAdvertOf(&presets.cfg, service.BuiltinReviewModules())
	}}
}

// presetInput is the preset input of the handoff's review-loop run.
func (r reviewed) presetInput(t *testing.T) any {
	t.Helper()
	var inputs map[string]any
	if err := json.Unmarshal([]byte(r.reviewRun(t).Run.InputsJSON), &inputs); err != nil {
		t.Fatal(err)
	}
	return inputs["preset"]
}

func TestTheWorkerAdvertisesItsReviewPresetsAndItsDefault(t *testing.T) {
	t.Parallel()
	presets := newPresetConfig(config.ReviewPreset{Name: "strict", Extends: "legato-v1", Description: "Every finding blocks"},
		config.ReviewPreset{Name: "broken", Extends: "nothing-there"})
	presets.set(func(rp *config.ReviewPassesConfig) { rp.Preset = "strict" })
	list, deflt := presetWorker(presets).AdvertPresets()
	if deflt != "strict" {
		t.Fatalf("default %q, want strict", deflt)
	}
	names := []string{}
	for _, p := range list {
		names = append(names, p.Name)
		if p.Name == "strict" && (p.Description != "Every finding blocks" || p.Digest != wantResolved(t, presets, "strict").Digest()) {
			t.Fatalf("strict advertised as %+v", p)
		}
	}
	// One that cannot be used is not offered.
	if got := strings.Join(names, ","); got != "legato-v1,scoped,scoped+fingerprints,scoped+groups,scoped+nits,strict" {
		t.Fatalf("advertised %s", got)
	}
}

func TestAMainsUnknownReviewPresetIsRefusedAtHandoff(t *testing.T) {
	t.Parallel()
	presets := newPresetConfig(strictPreset)
	opts := presetWorker(presets)
	worker := StartWorker(t, WorkerOptions{Name: "vm-1", GitHubRepositories: []string{"acme/*"}, ReviewPasses: &opts})
	main := liveMain(t, worker)
	paired := Pair(t, main, worker)
	taskID, _ := localTask(t, main, "Fix it", "", "")

	// The main's own preset of that name never travels: the worker has none.
	_, err := handOff(t, main, paired.InstanceID, taskID, func(r *service.TaskHandoffRequest) {
		r.Review = &service.ReviewPassOverride{Preset: "lenient"}
	})
	if !errors.Is(err, service.ErrWorkerRefused) || !strings.Contains(err.Error(), `this worker has no review preset "lenient"`) {
		t.Fatalf("an unknown preset: %v", err)
	}
	stillHome(t, main, worker, taskID)
}

func TestAChosenReviewPresetOpensTheWorkersLoopWithItAndTheMainSeesIt(t *testing.T) {
	t.Parallel()
	presets := newPresetConfig(strictPreset)
	opts := presetWorker(presets)
	r := newReviewedHandoff(t, WorkerOptions{ReviewPasses: &opts}, nil, &service.ReviewPassOverride{Preset: "strict"})
	r.main.StartConnections()
	want := wantResolved(t, presets, "strict")

	// The worker froze its own strict, and its run names it.
	l := r.handoffLoop(t)
	frozen, ok := l.FrozenPreset()
	if !ok || frozen.Name != "strict" || frozen.Digest != want.Digest() || frozen.Resolved != string(want.Canonical()) {
		t.Fatalf("the loop froze %+v, want strict at %s", frozen, want.Digest())
	}
	if got := r.presetInput(t); got != "strict" {
		t.Fatalf("the run's preset input = %v", got)
	}

	// The main's card says what runs.
	r.finish(t)
	eventually(t, "in review with its preset", func() bool {
		a := r.away(t)
		return a.Review != nil && a.Review.Preset == "strict" && a.Review.PresetDigest == want.Digest()
	})
}

func TestAHandoffNamingNoPresetFreezesTheWorkersDefault(t *testing.T) {
	t.Parallel()
	presets := newPresetConfig(strictPreset)
	presets.set(func(rp *config.ReviewPassesConfig) { rp.Preset = "strict" })
	opts := presetWorker(presets)
	r := newReviewedOn(t, WorkerOptions{ReviewPasses: &opts}, nil)
	if frozen, ok := r.handoffLoop(t).FrozenPreset(); !ok || frozen.Name != "strict" {
		t.Fatalf("the loop froze %+v, want the worker's default, strict", frozen)
	}
	if got := r.presetInput(t); got != "" {
		t.Fatalf("the run's preset input = %v, want none", got)
	}
}

func TestAWorkerWithoutTheReviewPresetFeatureIsSentNoPreset(t *testing.T) {
	t.Parallel()
	worker := StartWorker(t, WorkerOptions{Name: "legato-1", GitHubRepositories: []string{"acme/*"}, ReviewPasses: &ReviewPassOptions{},
		Handler: withoutFeatures(service.HandoffFeatureReviewPreset)})
	main := NewMain(t, MainOptions{Clock: worker.Clock})
	paired := Pair(t, main, worker)
	taskID, _ := localTask(t, main, "Fix it", "", "")

	// It would drop the preset and run its own default: refused.
	_, err := handOff(t, main, paired.InstanceID, taskID, func(r *service.TaskHandoffRequest) {
		r.Review = &service.ReviewPassOverride{Preset: "strict"}
	})
	if !errors.Is(err, service.ErrWorkerTooOld) || !strings.Contains(err.Error(), "too old for review_preset") {
		t.Fatalf("a preset to a worker without the feature: %v", err)
	}
	stillHome(t, main, worker, taskID)
}

func TestARetriedLoopOpensWithThePresetTheMainChose(t *testing.T) {
	t.Parallel()
	presets := newPresetConfig(strictPreset)
	opts := presetWorker(presets)
	// The first resolve is the override's check at accept, the second the
	// loop's opening there, which fails; the retry's succeeds.
	var calls atomic.Int32
	opts.Presets = func(ctx context.Context, name string) (service.ResolvedReviewPreset, error) {
		if calls.Add(1) == 2 {
			return service.ResolvedReviewPreset{}, errors.New("the preset store is busy")
		}
		return presets.resolve(ctx, name)
	}
	r := newReviewedHandoff(t, WorkerOptions{ReviewPasses: &opts}, nil, &service.ReviewPassOverride{Preset: "strict"})
	if calls.Load() < 2 {
		t.Fatalf("the loop's opening at accept was never tried (%d resolves)", calls.Load())
	}

	r.tick()
	if frozen, ok := r.handoffLoop(t).FrozenPreset(); !ok || frozen.Name != "strict" {
		t.Fatalf("the retried loop froze %+v, want the main's strict", frozen)
	}
	if got := r.presetInput(t); got != "strict" {
		t.Fatalf("the retried run's preset input = %v, want strict", got)
	}
}
