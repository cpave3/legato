package handofftest

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/service"
)

// LEG-1091: a live shadow eval of review-loop rides along with the real
// loop. Each real pass gets one shadow pass per variant, at the same pins,
// under the variant's preset; the real loop never waits for it and never
// sees it.

// shadowsLater is the engine's shadows, made once the worker's store is.
type shadowsLater struct {
	mu      sync.Mutex
	shadows *service.ReviewShadows
}

func (s *shadowsLater) PassStarted(ctx context.Context, start service.ReviewShadowStart) {
	s.mu.Lock()
	shadows := s.shadows
	s.mu.Unlock()
	if shadows != nil {
		shadows.PassStarted(ctx, start)
	}
}

// startedShadows is a shadow reviewer that starts nothing: it records each
// run (the real one is LEG-1092's).
type startedShadows struct {
	mu   sync.Mutex
	runs []service.ShadowPassRun
}

func (s *startedShadows) StartShadowPass(_ context.Context, run service.ShadowPassRun) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runs = append(s.runs, run)
	if run.Part > 0 {
		return fmt.Sprintf("ex-shadow-%s-%d", run.Pass.ID, run.Part), nil
	}
	return "ex-shadow-" + run.Pass.ID, nil
}

// shadowed is a handoff reviewed under legato-v1, with a shadow eval whose
// one variant reviews under the preset annotated.
type shadowed struct {
	reviewed
	reviewer *startedShadows
	max      int
}

func newShadowed(t *testing.T, max int) *shadowed {
	t.Helper()
	return newShadowedWith(t, max, nil)
}

// newShadowedWith is newShadowed whose shadow reviewer is live's (made with
// the worker's agent service), or the recording one when live is nil.
func newShadowedWith(t *testing.T, max int, live func(service.AgentService) service.ShadowReviewer) *shadowed {
	t.Helper()
	spec := service.LegatoV1ReviewPreset()
	spec.Name = "annotated"
	spec.Stages[service.ReviewFileAnnotatorsStage] = []service.ReviewModuleChoice{{Module: "size"}}
	return newShadowedUnder(t, max, live, spec, nil)
}

// newShadowedUnder is newShadowedWith whose one shadow variant, named as
// the preset spec, reviews under it; setup, when set, runs on the worker
// before the handoff's loop can start.
func newShadowedUnder(t *testing.T, max int, live func(service.AgentService) service.ShadowReviewer, spec service.ReviewPreset,
	setup func(r reviewed)) *shadowed {
	t.Helper()
	variant, err := service.BuiltinReviewModules().Resolve(spec)
	if err != nil {
		t.Fatal(err)
	}
	v1, err := service.BuiltinReviewModules().Resolve(service.LegatoV1ReviewPreset())
	if err != nil {
		t.Fatal(err)
	}
	later := &shadowsLater{}
	r := newReviewed(t, ReviewPassOptions{
		Presets: func(_ context.Context, name string) (service.ResolvedReviewPreset, error) {
			if name == variant.Name {
				return variant, nil
			}
			return v1, nil
		},
		Runtime: func(o service.ReviewPassOptions) service.ReviewPassOptions {
			o.Config, o.Advert = ReviewPassOptions{}.config, ReviewPassOptions{}.advert
			o.Shadows = later
			return o
		},
	})
	if setup != nil {
		setup(r)
	}
	s := &shadowed{reviewed: r, reviewer: &startedShadows{}, max: max}
	eval := workflowengine.LoadedEval{Name: "presets", Valid: true, Digest: "sha256:e", Eval: &workflowengine.Eval{Name: "presets",
		Kind: workflowengine.EvalLive, Mode: workflowengine.EvalModeShadow,
		Subject:  workflowengine.EvalSubject{Workflow: workflowengine.ReviewLoopWorkflowName},
		Variants: []workflowengine.Variant{{Name: "baseline"}, {Name: variant.Name, ReviewPreset: variant.Name}}}}
	later.mu.Lock()
	later.shadows = service.NewReviewShadows(r.worker.Store, service.ReviewShadowOptions{
		Evals:         func(context.Context) []workflowengine.LoadedEval { return []workflowengine.LoadedEval{eval} },
		SandboxOn:     func(context.Context) bool { return true },
		MaxConcurrent: func(context.Context) int { return s.max },
		Reviewer:      shadowReviewerOf(s, live),
	})
	later.mu.Unlock()
	return s
}

func shadowReviewerOf(s *shadowed, live func(service.AgentService) service.ShadowReviewer) service.ShadowReviewer {
	if live == nil {
		return s.reviewer
	}
	return live(s.worker.Agents)
}

func (s *shadowed) shadowPasses(t *testing.T) []store.ReviewShadowPass {
	t.Helper()
	loop := s.loop(t)
	passes, err := s.worker.Store.ReviewShadowPassesOfLoop(context.Background(), loop.LoopID)
	if err != nil {
		t.Fatal(err)
	}
	return passes
}

// Acceptance: with one shadow variant, each real pass gets one shadow pass
// at the same pins, its manifest and prompt under the variant's preset; a
// shadow pass that captured its review lets the next review since it.
func TestEachRealPassGetsAShadowPassAtItsPins(t *testing.T) {
	t.Parallel()
	s := newShadowed(t, 2)
	ctx := context.Background()
	toPassTwoAfter(t, s.reviewed, func() {
		passes := s.shadowPasses(t)
		if len(passes) != 1 {
			t.Fatalf("after pass 1, shadow passes %+v", passes)
		}
		if err := s.worker.Store.CaptureReviewShadowReview(ctx, passes[0].ID, `{"event":"COMMENT"}`); err != nil {
			t.Fatal(err)
		}
	})
	passes := s.shadowPasses(t)
	if len(passes) != 2 {
		t.Fatalf("shadow passes %+v; want one for each real pass", passes)
	}
	for i, p := range passes {
		n := i + 1
		real, err := s.worker.Store.ListHandoffReviewPRs(ctx, s.card, n)
		if err != nil {
			t.Fatal(err)
		}
		var want []service.ReviewShadowPin
		for _, l := range real {
			want = append(want, service.ReviewShadowPin{Number: l.Number, Branch: l.Branch, Base: l.Base, HeadSHA: l.HeadSHA, BaseSHA: l.BaseSHA})
		}
		var pins []service.ReviewShadowPin
		if err := json.Unmarshal([]byte(p.Pins), &pins); err != nil || !reflect.DeepEqual(pins, want) {
			t.Fatalf("shadow pass %d pins %s, %v; want the real pass's %+v", n, p.Pins, err, real)
		}
		var m service.ReviewPassManifest
		if p.Manifest == nil || json.Unmarshal([]byte(*p.Manifest), &m) != nil || m.Preset != "annotated" {
			t.Fatalf("shadow pass %d manifest %v; want annotated's", n, p.Manifest)
		}
		if p.Prompt == nil || m.Prompt.Bytes != len(*p.Prompt) || *p.Prompt == "" {
			t.Fatalf("shadow pass %d prompt %v, manifest's %+v", n, p.Prompt, m.Prompt)
		}
		if p.BaselinePass != i || m.Baseline.Pass != i {
			t.Errorf("shadow pass %d reviews since %d (manifest %d), want the real pass's %d", n, p.BaselinePass, m.Baseline.Pass, i)
		}
	}
	if passes[1].State != store.ReviewShadowReviewing || len(s.reviewer.runs) != 2 {
		t.Fatalf("pass 2 = %+v, runs %d", passes[1], len(s.reviewer.runs))
	}
	// The real loop is as it would be: its passes, legato-v1's, and only
	// the real review posted.
	if posted := s.worker.ReviewGitHub.Posted(); len(posted) != 1 {
		t.Fatalf("posted %d reviews; want only the real pass 1's", len(posted))
	}
	for n := 1; n <= 2; n++ {
		if m := manifestOf(t, s.pass(t, n)); m.Preset != "legato-v1" {
			t.Errorf("real pass %d ran %s", n, m.Preset)
		}
	}
}

// Acceptance: with max_concurrent 0 every shadow pass is skipped, nothing
// starts, and the real loop moves on as it does without them.
func TestWithNoPlaceEveryShadowPassIsSkippedAndTheRealLoopIsUnchanged(t *testing.T) {
	t.Parallel()
	s := newShadowed(t, 0)
	toPassTwo(t, s.reviewed)
	passes := s.shadowPasses(t)
	if len(passes) != 2 {
		t.Fatalf("shadow passes %+v", passes)
	}
	for _, p := range passes {
		if p.State != store.ReviewShadowSkipped || p.Reason != service.EvalSkipMaxConcurrent || p.Prompt != nil {
			t.Errorf("shadow pass %d = %+v", p.Pass, p)
		}
	}
	if len(s.reviewer.runs) != 0 {
		t.Fatalf("started %+v", s.reviewer.runs)
	}
	if p := s.pass(t, 2); p.BaselinePass == nil || *p.BaselinePass != 1 || p.State != service.ReviewPassReviewing {
		t.Fatalf("real pass 2 = %+v", p)
	}
}
