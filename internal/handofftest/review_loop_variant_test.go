package handofftest

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/service"
)

// startTrial starts the built-in review-loop as an eval's rotate trial of
// variant v (a real run with the variant bound, as rotate starts one) and
// opens its open step as the broker holder's tick does.
func (r reviewRun) startTrial(t *testing.T, v workflowengine.Variant, inputs map[string]string) (*store.WorkflowRunView, string) {
	t.Helper()
	ctx := context.Background()
	e := &workflowengine.Eval{Name: "review-presets", Subject: workflowengine.EvalSubject{Workflow: workflowengine.ReviewLoopWorkflowName}}
	bound := service.RunVariantFor(e, v)
	spec, err := json.Marshal(bound)
	if err != nil {
		t.Fatal(err)
	}
	trial := "trial-" + v.Name
	view, err := r.runs.Workflows.StartEvalRun(ctx, workflowengine.BuiltInReviewLoop(), inputs, service.EvalRunOptions{
		Variant: &bound,
		Recorded: func(runID string) error {
			return r.worker.Store.InsertEvalTrial(ctx, store.EvalTrial{ID: trial, EvalName: e.Name, EvalJSON: "{}", EvalDigest: "sha256:e",
				Mode: store.EvalTrialRotate, VariantName: v.Name, VariantJSON: string(spec), RunID: &runID, Status: store.EvalTrialApplied})
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	r.runs.Open(ctx)
	return r.show(t, view.Run.ID), trial
}

func TestATrialOfAReviewPresetVariantOpensItsLoopWithThePresetAndItsReviewerOnTheTier(t *testing.T) {
	t.Parallel()
	presets := newPresetConfig(config.ReviewPreset{Name: "scoped", Extends: "legato-v1"})
	want := wantResolved(t, presets, "scoped")
	r := newReviewRun(t, ReviewPassOptions{Presets: presets.resolve})
	// The step names claude-code; the variant's reviewer wins, on the
	// default reviewer tool (codex) at its tier careful.
	view, trial := r.startTrial(t, workflowengine.Variant{Name: "scoped-careful", ReviewPreset: "scoped", Tier: "careful"},
		map[string]string{"repo": "acme/widget", "pr_number": "12", "reviewer": "claude-code"})
	if view.Run.Status != "running" {
		t.Fatalf("run %s: %s", view.Run.Status, view.Run.Error)
	}
	if got := frozenOf(t, r, view); got.Name != "scoped" || got.Digest != want.Digest() {
		t.Fatalf("froze %+v, want scoped at %s", got, want.Digest())
	}
	rec, err := r.worker.Store.GetEvalTrial(context.Background(), trial)
	if err != nil || rec.ReviewPreset != "scoped" || rec.ReviewPresetDigest != want.Digest() {
		t.Fatalf("trial = %+v, %v; want scoped at %s", rec, err, want.Digest())
	}

	r.tick()
	session, err := r.worker.Store.GetAgentSessionInSlot(context.Background(), view.Run.TaskID, "reviewer")
	if err != nil || session == nil || session.AgentKind != "codex" {
		t.Fatalf("reviewer = %+v, %v; want codex", session, err)
	}
	r.submit(t, view.Run.TaskID, service.ReviewSubmission{Summary: "Clean."})
	if posted := r.worker.ReviewGitHub.Posted(); len(posted) != 1 || !strings.Contains(posted[0].Footer, "codex (tier careful)") {
		t.Fatalf("attribution = %+v", posted)
	}
}

func TestATrialOfTheBaselineOpensWithTheStepsChoicesAndRecordsTheDefaultPreset(t *testing.T) {
	t.Parallel()
	r := newReviewRun(t, ReviewPassOptions{})
	view, trial := r.startTrial(t, workflowengine.Variant{Name: "baseline"}, map[string]string{"repo": "acme/widget", "pr_number": "12", "reviewer": "claude-code"})
	if got := frozenOf(t, r, view); got.Name != service.ReviewPresetLegatoV1 {
		t.Fatalf("froze %+v", got)
	}
	if rec, err := r.worker.Store.GetEvalTrial(context.Background(), trial); err != nil || rec.ReviewPreset != service.ReviewPresetLegatoV1 || rec.ReviewPresetDigest == "" {
		t.Fatalf("trial = %+v, %v", rec, err)
	}
	r.tick()
	session, err := r.worker.Store.GetAgentSessionInSlot(context.Background(), view.Run.TaskID, "reviewer")
	if err != nil || session == nil || session.AgentKind != "claude-code" {
		t.Fatalf("reviewer = %+v, %v; want the step's claude-code", session, err)
	}
}
