package service_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/service"
)

const variantWorkflow = `schema_version: 2
name: health-check
title: Health check
steps:
  - id: check
    type: agent.run
    with: { prompt: Check }
`

const variantEval = `name: health
kind: live
subject: { workflow: health-check, step: check }
variants:
  - { name: baseline }
  - VARIANT
scorers:
  - { name: operator, kind: human, at: run, type: pass }
`

func variantConfig() *config.Config {
	return &config.Config{
		Adapters:       map[string]config.AdapterConfig{"some-tool": {Tiers: map[string]config.TierConfig{"deep": {}}}},
		Usage:          config.UsageConfig{Profiles: []config.UsageProfile{{Name: "Fallback", Agent: "some-tool", Tier: "deep"}}},
		ClaudeAccounts: []config.ClaudeAccount{{Name: "work"}},
	}
}

func checkVariant(t *testing.T, variant string, check workflowengine.EvalCheck) workflowengine.LoadedEval {
	t.Helper()
	root := t.TempDir()
	writeEvalTestFile(t, filepath.Join(root, "workflows", "health-check.yaml"), variantWorkflow)
	writeEvalTestFile(t, filepath.Join(root, "evals", "health.eval.yaml"), strings.Replace(variantEval, "VARIANT", variant, 1))
	loaded, err := evalServiceIn(t, root, check).Get(context.Background(), "health")
	if err != nil {
		t.Fatal(err)
	}
	return loaded
}

func TestAVariantWithAnUnknownTierProfileOrToolOrABareTierOrModelFailsValidation(t *testing.T) {
	t.Parallel()
	check := service.VariantCheck(service.VariantCheckOptions{
		Config: func() (*config.Config, error) { return variantConfig(), nil },
		Tools:  func() []string { return []string{"some-tool", "other-tool"} },
	})
	for variant, want := range map[string]struct{ path, message string }{
		"{ name: v, agent: some-tool, tier: shallow }":             {"variants[1].tier", `tier "shallow" is not configured for some-tool`},
		"{ name: v, agent: other-tool, tier: deep }":               {"variants[1].tier", `tier "deep" is not configured for other-tool`},
		"{ name: v, agent: no-tool, tier: deep }":                  {"variants[1].agent", `"no-tool" is not an agent tool`},
		"{ name: v, profile: Gone }":                               {"variants[1].profile", `"Gone" is not a usage profile`},
		"{ name: v, tier: deep }":                                  {"variants[1].tier", "without its agent"},
		"{ name: v, model: opus }":                                 {"variants[1].model", "without its agent"},
		"{ name: v, agent: some-tool, tier: deep, model: opus }":   {"variants[1].model", "a model and a tier"},
		"{ name: v, agent: no-tool }":                              {"variants[1].agent", `"no-tool" is not an agent tool`},
		"{ name: v, agent: some-tool, tier: deep, account: home }": {"variants[1].account", "account"},
	} {
		loaded := checkVariant(t, variant, check)
		if loaded.Valid {
			t.Fatalf("%s: valid", variant)
		}
		found := false
		for _, d := range loaded.Errors() {
			if strings.HasPrefix(d.Path, want.path) && strings.Contains(d.Message, want.message) {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s: errors %+v, want %s: %s", variant, loaded.Errors(), want.path, want.message)
		}
	}
}

func TestAVariantWithAToolAloneAModelAConfiguredTierOrProfileIsValid(t *testing.T) {
	t.Parallel()
	check := service.VariantCheck(service.VariantCheckOptions{
		Config: func() (*config.Config, error) { return variantConfig(), nil },
		Tools:  func() []string { return []string{"some-tool", "other-tool"} },
	})
	for _, variant := range []string{
		"{ name: v, agent: some-tool, tier: deep }",
		"{ name: v, profile: fallback }",
		// A tool with no tiers, on its default model or a model (LEG-1031).
		"{ name: v, agent: other-tool }",
		"{ name: v, agent: other-tool, model: manticore/sol }",
	} {
		if loaded := checkVariant(t, variant, check); !loaded.Valid {
			t.Fatalf("%s: %+v", variant, loaded.Errors())
		}
	}
}

func TestAVariantCheckThatCannotReadTheConfigurationSaysSo(t *testing.T) {
	t.Parallel()
	check := service.VariantCheck(service.VariantCheckOptions{Config: func() (*config.Config, error) { return nil, errors.New("broken yaml") }})
	loaded := checkVariant(t, "{ name: v, profile: Fallback }", check)
	if loaded.Valid || !strings.Contains(loaded.Errors()[0].Message, "broken yaml") {
		t.Fatalf("loaded = %+v", loaded.Errors())
	}
}

func TestAVariantOverASubjectStepThatPinsItsAccountIsWarned(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeEvalTestFile(t, filepath.Join(root, "workflows", "health-check.yaml"), strings.Replace(variantWorkflow, "{ prompt: Check }", "{ prompt: Check, agent: some-tool, tier: deep, account: work }", 1))
	writeEvalTestFile(t, filepath.Join(root, "evals", "health.eval.yaml"), strings.Replace(variantEval, "VARIANT", "{ name: v, profile: Fallback }", 1))
	check := service.VariantCheck(service.VariantCheckOptions{Config: func() (*config.Config, error) { return variantConfig(), nil }})
	loaded, err := evalServiceIn(t, root, check).Get(context.Background(), "health")
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.Valid || len(loaded.Warnings()) != 1 || !strings.Contains(loaded.Warnings()[0].Message, "pins its account") {
		t.Fatalf("errors %+v warnings %+v", loaded.Errors(), loaded.Warnings())
	}
}
