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

func TestAReviewPresetsCanonicalFormHoldsEveryReviewStageInOrder(t *testing.T) {
	t.Parallel()
	r := NewReviewModuleRegistry()
	for _, m := range []ReviewModule{
		{Stage: ReviewBaselineStage, Name: "b", Version: 1},
		{Stage: ReviewPartitionStage, Name: "p", Version: 2},
		{Stage: ReviewerRunnerStage, Name: "r<&>", Version: 1},
		{Stage: ReviewPublisherStage, Name: "g", Version: 3},
		{Stage: ReviewPromptSectionsStage, Name: "y", Version: 1},
		{Stage: ReviewPromptSectionsStage, Name: "x", Version: 1},
	} {
		mustRegisterReviewModule(t, r, m)
	}
	got, err := r.Resolve(ReviewPreset{Name: "tiny", Version: 7, Stages: map[ReviewStage][]ReviewModuleChoice{
		ReviewBaselineStage:       {{Module: "b"}},
		ReviewPartitionStage:      {{Module: "p"}},
		ReviewerRunnerStage:       {{Module: "r<&>"}},
		ReviewPublisherStage:      {{Module: "g"}},
		ReviewPromptSectionsStage: {{Module: "y"}, {Module: "x"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"name":"tiny","stages":[` +
		`{"modules":[],"stage":"skip"},` +
		`{"module":{"module":"b","options":{},"version":1},"stage":"baseline"},` +
		`{"modules":[],"stage":"widening"},` +
		`{"modules":[],"stage":"file-annotators"},` +
		`{"module":{"module":"p","options":{},"version":2},"stage":"partition"},` +
		`{"modules":[{"module":"y","options":{},"version":1},{"module":"x","options":{},"version":1}],"stage":"prompt-sections"},` +
		`{"module":{"module":"r<&>","options":{},"version":1},"stage":"reviewer-runner"},` +
		`{"modules":[],"stage":"submission-rules"},` +
		`{"modules":[],"stage":"finding-post-processors"},` +
		`{"module":{"module":"g","options":{},"version":3},"stage":"publisher"}` +
		`],"version":7}`
	if string(got.Canonical()) != want {
		t.Fatalf("canonical =\n%s\nwant\n%s", got.Canonical(), want)
	}
	// sha256 of the bytes above, from sha256sum.
	if d := got.Digest(); d != "sha256:8d347e5af06901fbceeb00d79e0556b709e4b39418427fd273a4a14762635cc7" {
		t.Fatalf("digest = %s", d)
	}
}

// legatoV1Canonical is legato-v1's canonical form, written out from the
// ticket's table (LEG-1065).
const legatoV1Canonical = `{"name":"legato-v1","stages":[` +
	`{"modules":[{"module":"rebase-carry","options":{},"version":1}],"stage":"skip"},` +
	`{"module":{"module":"last-posted-pass","options":{},"version":1},"stage":"baseline"},` +
	`{"modules":[],"stage":"widening"},` +
	`{"modules":[],"stage":"file-annotators"},` +
	`{"module":{"module":"one-reviewer","options":{},"version":1},"stage":"partition"},` +
	`{"modules":[` +
	`{"module":"header","options":{},"version":1},` +
	`{"module":"role","options":{},"version":1},` +
	`{"module":"checkout","options":{},"version":1},` +
	`{"module":"pull-requests","options":{},"version":1},` +
	`{"module":"task","options":{},"version":1},` +
	`{"module":"since-last-pass","options":{},"version":1},` +
	`{"module":"rebase","options":{},"version":1},` +
	`{"module":"blocking-bar","options":{},"version":1},` +
	`{"module":"what-to-do","options":{},"version":1},` +
	`{"module":"unable","options":{},"version":1}` +
	`],"stage":"prompt-sections"},` +
	`{"module":{"module":"agent","options":{},"version":1},"stage":"reviewer-runner"},` +
	`{"modules":[` +
	`{"module":"shape","options":{},"version":1},` +
	`{"module":"placement","options":{},"version":1},` +
	`{"module":"since-last-pass","options":{},"version":1},` +
	`{"module":"rulings","options":{},"version":1}` +
	`],"stage":"submission-rules"},` +
	`{"modules":[],"stage":"finding-post-processors"},` +
	`{"module":{"module":"github","options":{},"version":1},"stage":"publisher"}` +
	`],"version":1}`

// legatoV1Digest is legato-v1's digest. It never changes: a loop frozen on
// legato-v1 is told apart by it. A change to it is a change to legato-v1,
// which must be a new preset (or version) instead.
const legatoV1Digest = "sha256:d48d92a3662a5547c3b5c2ff57ad59092bd5e4586239d3363f827e20276f496f"

func TestTheBuiltInLegatoV1PresetIsTodaysReview(t *testing.T) {
	t.Parallel()
	got, err := BuiltinReviewModules().Resolve(LegatoV1ReviewPreset())
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Canonical()) != legatoV1Canonical {
		t.Fatalf("canonical =\n%s\nwant\n%s", got.Canonical(), legatoV1Canonical)
	}
	if got.Digest() != legatoV1Digest {
		t.Fatalf("digest = %s, want %s", got.Digest(), legatoV1Digest)
	}
	if got.Name != ReviewPresetLegatoV1 {
		t.Fatalf("name = %s", got.Name)
	}
	for _, stage := range ReviewStages {
		for _, m := range got.Modules(stage) {
			want := !(stage == ReviewerRunnerStage || stage == ReviewPublisherStage)
			if m.Deterministic != want {
				t.Errorf("%s: deterministic = %v", m.Ref(), m.Deterministic)
			}
		}
	}
}

func TestAReviewPresetsDigestChangesWithAModulesVersion(t *testing.T) {
	t.Parallel()
	r := NewReviewModuleRegistry()
	for _, m := range BuiltinReviewModules().Modules() {
		if m.Ref() == (ReviewModuleRef{Stage: ReviewSubmissionRulesStage, Name: "rulings"}) {
			m.Version = 2
		}
		mustRegisterReviewModule(t, r, m)
	}
	got, err := r.Resolve(LegatoV1ReviewPreset())
	if err != nil {
		t.Fatal(err)
	}
	if got.Digest() == legatoV1Digest {
		t.Fatal("the digest did not change with rulings' version")
	}
}
