package service

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// knowledgeTrialRun starts the steps as a trial of mode on f's store, with
// the knowledge steps over f's real service, its trial recorded as
// trialID; root says whether the trial has a knowledge root.
func knowledgeTrialRun(t *testing.T, f *knowledgeFixture, mode, trialID string, root bool, steps string) *store.WorkflowRunView {
	t.Helper()
	ctx := context.Background()
	if root {
		dir := filepath.Join(f.dataDir, "eval-knowledge", trialID)
		if _, err := f.svc.AddTrialRoot(ctx, trialID, dir); err != nil {
			t.Fatal(err)
		}
		writeAt(t, dir, "notes/Plan.md", "# Plan\n\nThe trial's own plan.\n")
		if _, err := f.svc.Scan(WithKnowledgeRoot(ctx, dir)); err != nil {
			t.Fatal(err)
		}
	}
	workflows := NewWorkflowService(f.db, []WorkflowExecutor{NewKnowledgeReadExecutor(f.svc), NewKnowledgeSearchExecutor(f.svc)})
	def, err := workflowengine.Parse("knowledge.yaml", []byte("schema_version: 2\nname: knowledge\ntitle: Knowledge\nsteps:\n"+steps))
	if err != nil {
		t.Fatal(err)
	}
	view, err := workflows.StartEvalRun(ctx, def, nil, EvalRunOptions{TrialMode: mode, Recorded: func(runID string) error {
		return f.db.InsertEvalTrial(ctx, store.EvalTrial{ID: trialID, EvalName: "smoke", Mode: mode, RunID: &runID, Status: "running"})
	}})
	if err != nil {
		t.Fatal(err)
	}
	after, err := workflows.Show(ctx, view.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	return after
}

const readAndSearchPlan = `  - id: page
    title: Read
    type: knowledge.read
    with: {path: notes/Plan.md}
  - id: found
    title: Search
    type: knowledge.search
    with: {query: plan}
`

// A pure trial's knowledge.read and knowledge.search read its own
// knowledge root, never the operator's vault (spec LEG-905 § Pure evals;
// review of LEG-927/926); a shadow reads the real vault, as its table says.
func TestAPureTrialsKnowledgeStepsReadItsOwnRoot(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{store.TrialPure, store.TrialShadow} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			f := newKnowledgeFixture(t)
			writeAt(t, f.vault, "notes/Plan.md", "# Plan\n\nThe operator's private plan.\n")
			if _, err := f.svc.Scan(context.Background()); err != nil {
				t.Fatal(err)
			}

			view := knowledgeTrialRun(t, f, mode, "et-1", true, readAndSearchPlan)

			want, other := "The trial's own plan.", "The operator's private plan."
			if mode == store.TrialShadow {
				want, other = other, want
			}
			page := stepOf(t, view, "page")
			markdown := page.OutputsJSON
			if page.Status != "succeeded" || !strings.Contains(markdown, want) || strings.Contains(markdown, other) {
				t.Fatalf("page step %s (%s) read %q, want %q", page.Status, page.Error, markdown, want)
			}
			found := stepOf(t, view, "found")
			if found.Status != "succeeded" {
				t.Fatalf("search step %s: %s", found.Status, found.Error)
			}
		})
	}
}

func TestAPureTrialWithNoKnowledgeRootRefusesItsKnowledgeSteps(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	writeAt(t, f.vault, "notes/Plan.md", "# Plan\n\nThe operator's private plan.\n")

	view := knowledgeTrialRun(t, f, store.TrialPure, "et-1", false, `  - id: page
    title: Read
    type: knowledge.read
    with: {path: notes/Plan.md}
`)

	wantStepFailed(t, view, "page", WorkflowStepShadowRefused)
}
