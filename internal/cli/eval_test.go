package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/cli"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/leaf/evalsession"
	"github.com/cpave3/legato/internal/service"
)

func loadEvalsFrom(t *testing.T, files map[string]string) []workflowengine.LoadedEval {
	t.Helper()
	root := t.TempDir()
	for name, data := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	folders := workflowengine.Folders("", filepath.Join(root, "workflows"), nil, "")
	return workflowengine.LoadEvals(workflowengine.EvalLoad{Folders: workflowengine.EvalFolders(folders), Workflows: workflowengine.DiscoverFolders(folders).Definitions})
}

const cliWorkflow = "schema_version: 2\nname: health\ntitle: Health\nsteps:\n  - id: check\n    title: Check\n    type: agent.run\n    with: {prompt: check}\n"

const cliEval = `name: health
kind: live
subject: { workflow: health, step: check }
mode: rotate
tags: [nightly]
variants: [{ name: baseline }, { name: fast, agent: tool-a, tier: quick }]
scorers:
  - { name: operator, kind: human, at: run, type: label, labels: [good, bad], pass_labels: [good] }
budget: { trials_per_day: 2 }
`

func TestEvalListAndValidateSayWhichEvalsLoadAndWhy(t *testing.T) {
	t.Parallel()
	loaded := loadEvalsFrom(t, map[string]string{
		"workflows/health.workflow.yaml": cliWorkflow,
		"evals/health.eval.yaml":         cliEval,
		"evals/lost.eval.yaml":           strings.Replace(strings.Replace(strings.Replace(cliEval, "mode: rotate", "mode: shadow", 1), "name: health", "name: lost", 1), "step: check", "step: gone", 1),
	})

	list := cli.EvalListText(loaded)
	for _, want := range []string{"health  ok\n  live · rotate of health (step check); variants baseline, fast; tags nightly", "lost  1 error"} {
		if !strings.Contains(list, want) {
			t.Errorf("list has no %q:\n%s", want, list)
		}
	}
	if tagged := cli.EvalsTagged(loaded, "nightly"); len(tagged) != 2 {
		t.Errorf("tagged = %d", len(tagged))
	}
	if tagged := cli.EvalsTagged(loaded, "weekly"); len(tagged) != 0 {
		t.Errorf("tagged weekly = %d", len(tagged))
	}

	validate := cli.EvalValidateText(loaded)
	if !strings.Contains(validate, "health: valid") || !strings.Contains(validate, "lost.eval.yaml:3:") || !strings.Contains(validate, `error: step "gone" is not in the subject workflow`) || !strings.Contains(validate, "lost: invalid") {
		t.Errorf("validate:\n%s", validate)
	}

	show := cli.EvalShowText(loaded[0])
	for _, want := range []string{"kind: live · rotate", "fast: tool-a · quick", "operator: human at run, label", "budget: 2 trials a day, meter ceiling 80%", "digest: sha256:"} {
		if !strings.Contains(show, want) {
			t.Errorf("show has no %q:\n%s", want, show)
		}
	}
}

func TestEvalTraceTextSaysWhatIsNotKnownNeverZero(t *testing.T) {
	t.Parallel()
	calls, wall := int64(3), int64(12_500)
	notCaptured := service.Coverage{State: service.CoverageNotCaptured, Reason: "no_usage_source"}
	trace := &service.RunTrace{RunID: "run-1", Workflow: "health", Steps: []service.StepTrace{{
		Path: "check", Status: "succeeded",
		Retries: service.Signal[int64]{Value: new(int64), Coverage: service.Coverage{State: service.CoverageCaptured}},
		Attempts: []service.AttemptTrace{{ID: "a1", Number: 1, Status: "succeeded", ExecutionID: "ex-1", Session: &evalsession.Report{Observed: 32768, Compactions: []evalsession.Compaction{{DurationMS: 5}}}, TraceSums: service.TraceSums{
			WallMS:    service.Signal[int64]{Value: &wall, Coverage: service.Coverage{State: service.CoverageCaptured}},
			Tokens:    service.Signal[service.TraceTokens]{Coverage: notCaptured},
			ToolCalls: service.Signal[service.TraceToolCalls]{Value: &service.TraceToolCalls{Total: calls, ByName: map[string]int64{"read": 2, "legato/report_stage": 1}}, Coverage: service.Coverage{State: service.CoverageCaptured}},
			Stalls:    service.Signal[int64]{Value: new(int64), Coverage: service.Coverage{State: service.CoveragePartial, Reason: "card_level"}},
		}}},
	}}}
	text := cli.EvalTraceText(trace)
	for _, want := range []string{"health", "check", "attempt 1", "ex-1", "observed 32768", "5ms  unavailable -> unavailable", "wall 12.5s", "tokens not captured (no_usage_source)", "tool calls 3", "legato/report_stage 1", "stalls 0 partial (card_level)"} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "tokens 0") {
		t.Errorf("unknown tokens read as zero:\n%s", text)
	}
}

// legato eval show says what the eval spent of its budget (LEG-920): each
// cap it sets, against what it spent, and meter_ceiling.
func TestEvalBudgetTextSaysWhatWasSpentOfEachCap(t *testing.T) {
	t.Parallel()
	budget := &workflowengine.EvalBudget{TrialsPerDay: 2, TokensPerWeek: 9000, MeterCeiling: 70}
	got := cli.EvalBudgetText(budget, service.EvalBudgetUse{TrialsToday: 1, TokensToday: 300, TokensWeek: 4500})
	want := "  budget: 1 of 2 trials today, 4500 of 9000 tokens in the last 7 days; meter_ceiling 70%\n"
	if got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
	if got := cli.EvalBudgetText(nil, service.EvalBudgetUse{TrialsToday: 3, TokensToday: 12}); got != "  budget: none (3 trials, 12 tokens today); meter_ceiling 80%\n" {
		t.Fatalf("no budget: %q", got)
	}
}

func TestEvalShowListsAStagedEvalsStages(t *testing.T) {
	t.Parallel()
	e, diagnostics := workflowengine.CheckEval("staged.eval.yaml", []byte(`name: staged
kind: pure
subject: { workflow: review-loop }
variants:
  - { name: legato-v1, review_preset: legato-v1 }
  - { name: scoped, review_preset: scoped }
cases:
  - { name: a, inputs: { repo: acme/app, pr_number: 1 }, fixture: { files: f } }
  - { name: b, inputs: { repo: acme/app, pr_number: 2 }, fixture: { files: f } }
stages:
  - { name: screen, variant: { agent: claude-code, tier: small }, repeats: 1 }
  - { name: deep, after: screen, gate: { scorer: ok, within: 0.1 }, cases: [a], repeats: 2 }
scorers:
  - { name: ok, kind: check, at: run, type: pass, check: { field: outputs.x, empty: false } }
`))
	if e == nil {
		t.Fatalf("does not decode: %+v", diagnostics)
	}
	text := cli.EvalStagesText(e)
	for _, want := range []string{"the baseline legato-v1 always goes on", "screen: every case × 2 variants × 1 repeats, each variant on agent claude-code, tier small",
		"deep: a × 2 variants × 2 repeats", "after screen, the variants with ok mean within 0.1 of the baseline's"} {
		if !strings.Contains(text, want) {
			t.Errorf("stages have no %q:\n%s", want, text)
		}
	}
}
