package service_test

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/service"
)

const reviewVariantEval = `name: review-presets
kind: live
subject: { workflow: review-loop }
mode: rotate
variants:
  - { name: baseline }
  - VARIANT
scorers:
  - { name: operator, kind: human, at: run, type: pass }
`

// reviewVariantConfig is a Legato whose reviewer is codex, with a tier
// careful, and whose review presets are scoped (extending legato-v1) and
// broken (a module there is none of).
func reviewVariantConfig() *config.Config {
	cfg := variantConfig()
	cfg.Adapters["codex"] = config.AdapterConfig{Tiers: map[string]config.TierConfig{"careful": {}}}
	cfg.ReviewPasses.Reviewer = config.ReviewerAgentConfig{Agent: "codex"}
	cfg.ReviewPasses.Presets = []config.ReviewPreset{
		{Name: "scoped", Extends: "legato-v1"},
		{Name: "broken", Extends: "legato-v1", Stages: map[string]config.ReviewStage{"publisher": {{Module: "carrier-pigeon"}}}},
	}
	return cfg
}

func checkReviewVariant(t *testing.T, variant string) workflowengine.LoadedEval {
	t.Helper()
	root := t.TempDir()
	writeEvalTestFile(t, filepath.Join(root, "evals", "review.eval.yaml"), strings.Replace(reviewVariantEval, "VARIANT", variant, 1))
	check := service.VariantCheck(service.VariantCheckOptions{
		Config: func() (*config.Config, error) { return reviewVariantConfig(), nil },
		Tools:  func() []string { return []string{"claude-code", "codex", "some-tool"} },
	})
	loaded, err := evalServiceIn(t, root, check).Get(context.Background(), "review-presets")
	if err != nil {
		t.Fatal(err)
	}
	return loaded
}

func TestAReviewLoopVariantWithAKnownPresetAndTheReviewersTierIsValid(t *testing.T) {
	t.Parallel()
	for _, variant := range []string{
		"{ name: v, review_preset: scoped }",
		"{ name: v, review_preset: legato-v1, tier: careful }",
		"{ name: v, review_preset: scoped, agent: some-tool, tier: deep }",
		"{ name: v, review_preset: scoped, agent: claude-code, account: work }",
		"{ name: v, model: manticore/sol }",
	} {
		if loaded := checkReviewVariant(t, variant); !loaded.Valid {
			t.Fatalf("%s: %+v", variant, loaded.Errors())
		}
	}
}

func TestAReviewLoopVariantWithAnUnknownOrUnusablePresetOrAReviewerTierNotConfiguredFailsValidation(t *testing.T) {
	t.Parallel()
	for variant, want := range map[string]struct{ path, message string }{
		"{ name: v, review_preset: scopd }":                 {"variants[1].review_preset", `"scopd"`},
		"{ name: v, review_preset: broken }":                {"variants[1].review_preset", "carrier-pigeon"},
		"{ name: v, review_preset: scoped, tier: shallow }": {"variants[1].tier", `tier "shallow" is not configured for codex`},
		"{ name: v, agent: some-tool, tier: careful }":      {"variants[1].tier", `tier "careful" is not configured for some-tool`},
	} {
		loaded := checkReviewVariant(t, variant)
		if loaded.Valid || !slices.ContainsFunc(loaded.Errors(), func(d workflowengine.Diagnostic) bool {
			return d.Path == want.path && strings.Contains(d.Message, want.message)
		}) {
			t.Fatalf("%s: errors %+v, want %s: %s", variant, loaded.Errors(), want.path, want.message)
		}
	}
}

func TestAReviewLoopVariantAppliesToTheLoopsOpenStep(t *testing.T) {
	t.Parallel()
	e := &workflowengine.Eval{Name: "review-presets", Subject: workflowengine.EvalSubject{Workflow: workflowengine.ReviewLoopWorkflowName}}
	bound := service.RunVariantFor(e, workflowengine.Variant{Name: "scoped", ReviewPreset: "scoped"})
	if !bound.AppliesTo("open", "open") || bound.AppliesTo("review/1/pass", "pass") {
		t.Fatalf("bound = %+v", bound)
	}
	e.Subject.Step = "review"
	if bound := service.RunVariantFor(e, workflowengine.Variant{Name: "scoped", ReviewPreset: "scoped"}); !bound.AppliesTo("open", "open") {
		t.Fatalf("with subject.step review, bound = %+v", bound)
	}
}
