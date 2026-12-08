package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/cli"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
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
