package service

import (
	"context"
	"errors"
	"testing"
)

// testReviewModules is a registry with one module in every review stage,
// and a few more to refuse presets with.
func testReviewModules(t *testing.T) *ReviewModuleRegistry {
	t.Helper()
	r := NewReviewModuleRegistry()
	for _, stage := range ReviewStages {
		mustRegisterReviewModule(t, r, ReviewModule{Stage: stage, Name: "plain", Version: 1, Deterministic: true})
	}
	mustRegisterReviewModule(t, r, ReviewModule{Stage: ReviewWideningStage, Name: "needs-plain-baseline", Version: 1,
		Requires: []ReviewModuleRef{{Stage: ReviewBaselineStage, Name: "other"}}})
	mustRegisterReviewModule(t, r, ReviewModule{Stage: ReviewBaselineStage, Name: "other", Version: 1})
	mustRegisterReviewModule(t, r, ReviewModule{Stage: ReviewFileAnnotatorsStage, Name: "rival", Version: 1,
		Conflicts: []ReviewModuleRef{{Stage: ReviewWideningStage, Name: "plain"}}})
	return r
}

func mustRegisterReviewModule(t *testing.T, r *ReviewModuleRegistry, m ReviewModule) {
	t.Helper()
	if err := r.Register(m); err != nil {
		t.Fatal(err)
	}
}

// plainReviewPreset chooses "plain" in every single review stage and
// nothing in the list stages.
func plainReviewPreset() ReviewPreset {
	p := ReviewPreset{Name: "plain", Version: 1, Stages: map[ReviewStage][]ReviewModuleChoice{}}
	for _, stage := range ReviewStages {
		if stage.Kind() == ReviewStageSingle {
			p.Stages[stage] = []ReviewModuleChoice{{Module: "plain"}}
		}
	}
	return p
}

func TestAReviewPresetIsRefusedWithItsReason(t *testing.T) {
	t.Parallel()
	r := testReviewModules(t)
	cases := []struct {
		name   string
		edit   func(p *ReviewPreset)
		reason ReviewPresetRefusal
		stage  ReviewStage
		module string
	}{
		{"a single review stage with no module", func(p *ReviewPreset) { delete(p.Stages, ReviewPartitionStage) },
			ReviewPresetNotOneModule, ReviewPartitionStage, ""},
		{"a single review stage with two modules", func(p *ReviewPreset) {
			p.Stages[ReviewBaselineStage] = []ReviewModuleChoice{{Module: "plain"}, {Module: "other"}}
		}, ReviewPresetNotOneModule, ReviewBaselineStage, ""},
		{"a module the review stage does not have", func(p *ReviewPreset) {
			p.Stages[ReviewSkipStage] = []ReviewModuleChoice{{Module: "rebase-carry"}}
		}, ReviewPresetUnknownModule, ReviewSkipStage, "rebase-carry"},
		{"a module of another review stage", func(p *ReviewPreset) {
			p.Stages[ReviewWideningStage] = []ReviewModuleChoice{{Module: "rival"}}
		}, ReviewPresetUnknownModule, ReviewWideningStage, "rival"},
		{"a review stage there is not", func(p *ReviewPreset) {
			p.Stages["subject"] = []ReviewModuleChoice{{Module: "plain"}}
		}, ReviewPresetUnknownStage, "subject", ""},
		{"a module whose requires is not met", func(p *ReviewPreset) {
			p.Stages[ReviewWideningStage] = []ReviewModuleChoice{{Module: "needs-plain-baseline"}}
		}, ReviewPresetUnmetRequires, ReviewWideningStage, "needs-plain-baseline"},
		{"two modules that conflict", func(p *ReviewPreset) {
			p.Stages[ReviewWideningStage] = []ReviewModuleChoice{{Module: "plain"}}
			p.Stages[ReviewFileAnnotatorsStage] = []ReviewModuleChoice{{Module: "rival"}}
		}, ReviewPresetConflict, ReviewFileAnnotatorsStage, "rival"},
		{"options for a module that takes none", func(p *ReviewPreset) {
			p.Stages[ReviewPublisherStage] = []ReviewModuleChoice{{Module: "plain", Options: map[string]any{"draft": true}}}
		}, ReviewPresetOptions, ReviewPublisherStage, "plain"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := plainReviewPreset()
			tc.edit(&p)
			_, err := r.Resolve(p)
			var refused *ReviewPresetError
			if !errors.As(err, &refused) {
				t.Fatalf("Resolve = %v, want a *ReviewPresetError", err)
			}
			if refused.Reason != tc.reason || refused.Stage != tc.stage || refused.Module != tc.module || refused.Preset != "plain" {
				t.Fatalf("refused = %+v, want reason %s, stage %q, module %q", *refused, tc.reason, tc.stage, tc.module)
			}
			if refused.Error() == "" {
				t.Fatal("a refusal says nothing")
			}
		})
	}
}

func TestAReviewPresetWithAModuleInEverySingleReviewStageResolves(t *testing.T) {
	t.Parallel()
	r := testReviewModules(t)
	p := plainReviewPreset()
	p.Stages[ReviewBaselineStage] = []ReviewModuleChoice{{Module: "other"}}
	p.Stages[ReviewWideningStage] = []ReviewModuleChoice{{Module: "needs-plain-baseline"}, {Module: "plain"}}
	got, err := r.Resolve(p)
	if err != nil {
		t.Fatal(err)
	}
	if m := got.Module(ReviewBaselineStage); m.Name != "other" {
		t.Fatalf("baseline = %+v", m)
	}
	if ms := got.Modules(ReviewWideningStage); len(ms) != 2 || ms[0].Name != "needs-plain-baseline" || ms[1].Name != "plain" {
		t.Fatalf("widening = %+v", ms)
	}
	if ms := got.Modules(ReviewPromptSectionsStage); len(ms) != 0 {
		t.Fatalf("prompt sections = %+v", ms)
	}
}

func TestAReviewModuleIsRefusedARegistryThatCannotTellItApart(t *testing.T) {
	t.Parallel()
	r := NewReviewModuleRegistry()
	mustRegisterReviewModule(t, r, ReviewModule{Stage: ReviewSkipStage, Name: "a", Version: 1})
	for name, m := range map[string]ReviewModule{
		"the same name in the same review stage":    {Stage: ReviewSkipStage, Name: "a", Version: 2},
		"no name":                                   {Stage: ReviewSkipStage, Version: 1},
		"no version":                                {Stage: ReviewSkipStage, Name: "b"},
		"a review stage there is not":               {Stage: "subject", Name: "a", Version: 1},
		"an implementation of another review stage": {Stage: ReviewSkipStage, Name: "c", Version: 1, Impl: fixedReviewBaseline{}},
	} {
		if err := r.Register(m); err == nil {
			t.Errorf("%s: registered", name)
		}
	}
	// The same name in another review stage is another module.
	mustRegisterReviewModule(t, r, ReviewModule{Stage: ReviewBaselineStage, Name: "a", Version: 1, Impl: fixedReviewBaseline{}})
}

// fixedReviewBaseline is a Baseline module that always names pass 1.
type fixedReviewBaseline struct{}

func (fixedReviewBaseline) Baseline(context.Context, ReviewBaselineInput) (ReviewBaseline, error) {
	return ReviewBaseline{Pass: 1}, nil
}
