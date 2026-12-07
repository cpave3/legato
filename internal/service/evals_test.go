package service_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/service"
)

func writeEvalTestFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// evalServiceIn is an eval service over a config folder holding a
// workflows folder (and the evals folder beside it), with the built-in
// workflows as the workflows it may name.
func evalServiceIn(t *testing.T, root string, checks ...workflowengine.EvalCheck) *service.EvalService {
	t.Helper()
	folders := workflowengine.Folders("", filepath.Join(root, "workflows"), nil, "")
	return service.NewEvalService(service.EvalServiceOptions{
		WorkflowFolders: func(context.Context) []workflowengine.Folder { return folders },
		Workflows: func(context.Context) []*workflowengine.Definition {
			return workflowengine.WithBuiltIns(workflowengine.DiscoverFolders(folders), service.BuiltInWorkflows()...).Definitions
		},
		Checks: checks,
	})
}

const learnEval = `name: curation
kind: live
subject: { workflow: review-loop }
tags: [learn]
scorers:
  - { name: operator, kind: human, at: run, type: label, labels: [good, bad], pass_labels: [good] }
`

func TestTheEvalServiceListsValidAndInvalidEvalsAgainstTheWorkflows(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeEvalTestFile(t, filepath.Join(root, "evals", "curation.eval.yaml"), learnEval)
	writeEvalTestFile(t, filepath.Join(root, "evals", "ghost.eval.yaml"), "name: ghost\nkind: live\nsubject: { workflow: no-such-workflow }\nscorers:\n  - { name: operator, kind: human, at: run, type: pass }\n")
	svc := evalServiceIn(t, root)

	listed := svc.List(context.Background())
	if len(listed) != 2 {
		t.Fatalf("listed %d evals", len(listed))
	}
	byName := map[string]service.EvalSummary{}
	for _, loaded := range listed {
		byName[loaded.Name] = service.SummarizeEval(loaded)
	}
	if curation := byName["curation"]; !curation.Valid || curation.Subject.Workflow != "review-loop" || curation.Kind != workflowengine.EvalLive || curation.Tags[0] != "learn" || curation.Scorers != 1 {
		t.Fatalf("curation = %+v", curation)
	}
	if ghost := byName["ghost"]; ghost.Valid || len(ghost.Errors) != 1 || ghost.Errors[0].Path != "subject.workflow" {
		t.Fatalf("ghost = %+v", ghost)
	}

	if _, err := svc.Get(context.Background(), "nothing"); !errors.Is(err, service.ErrEvalNotFound) {
		t.Fatalf("Get(nothing) = %v", err)
	}
	got, err := svc.Get(context.Background(), "curation")
	if err != nil || got.Eval == nil || got.ScorerDigests["operator"] == "" {
		t.Fatalf("Get(curation) = %+v, %v", got, err)
	}
}

func TestTheEvalServiceAddsItsChecksAndChecksAFileAnywhere(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	elsewhere := filepath.Join(t.TempDir(), "draft.eval.yaml")
	writeEvalTestFile(t, elsewhere, learnEval)
	svc := evalServiceIn(t, root, func(e *workflowengine.Eval) []workflowengine.Diagnostic {
		return []workflowengine.Diagnostic{e.Diagnostic(workflowengine.SeverityWarning, "tags", "a warning from the service")}
	})

	checked := svc.CheckFile(context.Background(), elsewhere)
	if !checked.Valid || len(checked.Warnings()) != 1 || checked.Warnings()[0].Message != "a warning from the service" {
		t.Fatalf("checked = %+v", checked)
	}
}

// With no eval file in any folder, listing the evals reads no workflow:
// the rotate and shadow hooks of every run, every run's end and the sweep
// list them, so the common case of no evals costs a directory read
// (review of LEG-911).
func TestListingNoEvalsDiscoversNoWorkflows(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	folders := workflowengine.Folders("", filepath.Join(root, "workflows"), nil, "")
	discovered := 0
	evals := service.NewEvalService(service.EvalServiceOptions{
		WorkflowFolders: func(context.Context) []workflowengine.Folder { return folders },
		Workflows: func(context.Context) []*workflowengine.Definition {
			discovered++
			return service.BuiltInWorkflows()
		},
	})
	// A folder that holds other files, but no eval.
	writeEvalTestFile(t, filepath.Join(root, "evals", "README.md"), "notes\n")

	if got := evals.List(context.Background()); len(got) != 0 {
		t.Fatalf("evals = %+v, want none", got)
	}
	if discovered != 0 {
		t.Fatalf("workflows discovered %d times with no eval file", discovered)
	}

	writeEvalTestFile(t, filepath.Join(root, "evals", "curation.eval.yaml"), learnEval)
	if got := evals.List(context.Background()); len(got) != 1 || !got[0].Valid {
		t.Fatalf("evals = %+v, want curation, valid", got)
	}
	if discovered == 0 {
		t.Fatal("an eval was checked without the workflows")
	}
}
