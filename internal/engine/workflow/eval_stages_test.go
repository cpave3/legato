package workflow

import (
	"strings"
	"testing"
)

const stagedBase = `name: staged
kind: pure
subject: { workflow: review-loop }
variants:
  - { name: legato-v1, review_preset: legato-v1 }
  - { name: scoped, review_preset: scoped }
cases:
  - { name: a, inputs: { repo: acme/app, pr_number: 1 }, fixture: { files: f } }
  - { name: b, inputs: { repo: acme/app, pr_number: 2 }, fixture: { files: f } }
scorers:
  - { name: recall, kind: check, at: run, type: pass, check: { field: review.blocking, empty: false } }
  - { name: precision, kind: human, at: run, type: ratio, findings: review }
  - { name: per-pass, kind: check, at: { step: review/pass }, type: pass, check: { field: review.pass.blocking, empty: false } }
`

func stagedProblems(t *testing.T, stages string) []string {
	t.Helper()
	_, diagnostics := CheckEval("staged.eval.yaml", []byte(stagedBase+stages))
	var out []string
	for _, d := range diagnostics {
		if d.Severity == SeverityError {
			out = append(out, d.Message)
		}
	}
	return out
}

func TestAStagedEvalLoads(t *testing.T) {
	t.Parallel()
	e, diagnostics := CheckEval("staged.eval.yaml", []byte(stagedBase+`stages:
  - { name: screen, variant: { agent: claude-code, tier: small }, cases: [a], repeats: 1 }
  - name: deep
    after: screen
    gate: [{ scorer: recall, within: 0.1 }, { keep_top: 1, by: recall }]
    repeats: 2
`))
	for _, d := range diagnostics {
		if d.Severity == SeverityError {
			t.Fatalf("a valid staged eval: %s", d.Message)
		}
	}
	if !e.Staged() || len(e.Stages[1].Gate) != 2 || e.Stages[1].Gate[1].KeepTop != 1 || e.BaselineVariant() != "legato-v1" {
		t.Fatalf("decoded %+v", e.Stages)
	}
	if cases := e.StageCases(e.Stages[0]); len(cases) != 1 || cases[0].Name != "a" {
		t.Fatalf("screen cases %+v", cases)
	}
	if got := e.Stages[0].Variant.Apply(e.Variants[1]); got.Agent != "claude-code" || got.Tier != "small" || got.ReviewPreset != "scoped" || got.Name != "scoped" {
		t.Fatalf("the screen's scoped is %+v", got)
	}
	one, _ := CheckEval("staged.eval.yaml", []byte(stagedBase+`stages:
  - { name: screen }
  - { name: deep, after: screen, gate: { scorer: recall, min_mean: 0.5 } }
`))
	if len(one.Stages[1].Gate) != 1 || one.Stages[1].Gate[0].MinMean == nil {
		t.Fatalf("a gate of one rule: %+v", one.Stages[1].Gate)
	}
}

func TestAStagedEvalsMistakesAreRefused(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ stages, want string }{
		"first gated":    {"stages:\n  - { name: screen, gate: { scorer: recall, min_mean: 1 } }\n", "nothing before it to gate on"},
		"no gate":        {"stages:\n  - { name: screen }\n  - { name: deep, after: screen }\n", "needs a gate"},
		"wrong after":    {"stages:\n  - { name: screen }\n  - { name: deep, after: deep, gate: { scorer: recall, min_mean: 1 } }\n", "must name the stage before it"},
		"unknown case":   {"stages:\n  - { name: screen, cases: [c] }\n", `no case "c"`},
		"unknown scorer": {"stages:\n  - { name: screen }\n  - { name: deep, after: screen, gate: { scorer: nope, min_mean: 1 } }\n", `no scorer "nope"`},
		"human scorer":   {"stages:\n  - { name: screen }\n  - { name: deep, after: screen, gate: { scorer: precision, min_mean: 1 } }\n", "the operator's"},
		"step scorer":    {"stages:\n  - { name: screen }\n  - { name: deep, after: screen, gate: { scorer: per-pass, min_mean: 1 } }\n", "a gate reads a scorer at run"},
		"two rule kinds": {"stages:\n  - { name: screen }\n  - { name: deep, after: screen, gate: { scorer: recall, min_mean: 1, within: 0.1 } }\n", "one of min_mean"},
		"keep_top no by": {"stages:\n  - { name: screen }\n  - { name: deep, after: screen, gate: { keep_top: 2 } }\n", "keep_top is a number"},
		"stage twice":    {"stages:\n  - { name: screen }\n  - { name: screen, after: screen, gate: { scorer: recall, min_mean: 1 } }\n", "named twice"},
		"model and tier": {"stages:\n  - { name: screen, variant: { tier: a, model: b } }\n", "a model or a tier"},
		"unknown field":  {"stages:\n  - { name: screen, gate: { scorer: recall, minimum: 1 } }\n", "minimum"},
	} {
		problems := stagedProblems(t, c.stages)
		if !strings.Contains(strings.Join(problems, "\n"), c.want) {
			t.Errorf("%s: problems %q, want one with %q", name, problems, c.want)
		}
	}
	live := strings.Replace(stagedBase, "kind: pure", "kind: live", 1)
	live = strings.Replace(live, "cases:\n  - { name: a, inputs: { repo: acme/app, pr_number: 1 }, fixture: { files: f } }\n  - { name: b, inputs: { repo: acme/app, pr_number: 2 }, fixture: { files: f } }\n", "", 1)
	_, diagnostics := CheckEval("live.eval.yaml", []byte(live+"stages:\n  - { name: screen }\n"))
	if !strings.Contains(diagnosticText(diagnostics), "stages are a pure eval's") {
		t.Errorf("a live eval with stages: %s", diagnosticText(diagnostics))
	}
	_, diagnostics = CheckEval("base.eval.yaml", []byte(strings.Replace(stagedBase, "{ name: scoped, review_preset: scoped }", "{ name: scoped, review_preset: scoped, baseline: true }", 1)))
	if !strings.Contains(diagnosticText(diagnostics), "this eval has no stages") {
		t.Errorf("baseline without stages: %s", diagnosticText(diagnostics))
	}
}

func TestAStageVariantIsRefusedOverProfileVariants(t *testing.T) {
	t.Parallel()
	_, diagnostics := CheckEval("profiles.eval.yaml", []byte(`name: profiles
kind: pure
subject:
  inputs: { goal: { type: string, required: true } }
  steps:
    - { id: work, title: Work, type: agent.run, with: { prompt: "${{ workflow.inputs.goal }}" } }
  step: work
variants: [{ name: base }, { name: thrifty, profile: Thrifty }]
cases: [{ name: a, inputs: { goal: tidy }, fixture: { files: f } }]
stages:
  - { name: screen, variant: { model: small-model } }
scorers:
  - { name: ok, kind: check, at: run, type: pass, check: { field: inputs.goal, empty: false } }
`))
	if !strings.Contains(diagnosticText(diagnostics), "name a usage profile cannot take one") {
		t.Fatalf("a stage variant over a profile variant: %s", diagnosticText(diagnostics))
	}
}

func diagnosticText(diagnostics []Diagnostic) string {
	var b strings.Builder
	for _, d := range diagnostics {
		b.WriteString(d.Message + "\n")
	}
	return b.String()
}

func mean(v float64) *float64 { return &v }

func TestAGateKeepsTheBaselineAndDropsWhatItsRulesRefuse(t *testing.T) {
	t.Parallel()
	variants := []string{"base", "close", "worse", "best", "silent"}
	scores := map[string]map[string]GateScore{
		"base":  {"recall": {Mean: mean(0.6), N: 3}},
		"close": {"recall": {Mean: mean(0.55), N: 3}},
		"worse": {"recall": {Mean: mean(0.3), N: 3}},
		"best":  {"recall": {Mean: mean(0.9), N: 3}},
	}
	within := 0.1
	verdicts := DecideGate(StageGate{{Scorer: "recall", Within: &within}}, variants, "base", scores)
	passed := map[string]bool{}
	for _, v := range verdicts {
		passed[v.Variant] = v.Passed
	}
	if !passed["base"] || !passed["close"] || passed["worse"] || !passed["best"] || passed["silent"] {
		t.Fatalf("within 0.1: %+v", verdicts)
	}
	if v := verdicts[2]; !strings.Contains(v.Reason, "more than 0.1 under the baseline's 0.6") {
		t.Fatalf("worse's reason %q", v.Reason)
	}
	if v := verdicts[4]; !strings.Contains(v.Reason, "no recall score") {
		t.Fatalf("silent's reason %q", v.Reason)
	}
	top := DecideGate(StageGate{{KeepTop: 1, By: "recall"}}, variants, "base", scores)
	for _, v := range top {
		if want := v.Variant == "base" || v.Variant == "best"; v.Passed != want {
			t.Fatalf("keep_top 1: %+v", top)
		}
	}
	min := 0.95
	all := DecideGate(StageGate{{Scorer: "recall", MinMean: &min}}, variants, "base", scores)
	if !all[0].Passed || !all[0].Baseline || !strings.Contains(all[0].Reason, "baseline goes on") {
		t.Fatalf("the baseline under min_mean: %+v", all[0])
	}
}
