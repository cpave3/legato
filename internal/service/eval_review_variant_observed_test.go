package service

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/storetest"
)

// A review-loop variant that names a review preset is observed through the
// reviewers of its loop's pass steps, which the review engine starts and
// counts to each pass step through its usage span (LEG-1095), so its
// trials are counted and the scorecard gives each preset a row.

// reviewLoopTrialRun records a pure trial's run of review-loop bound to a
// preset variant, with two pass steps and a reviewer on each, as the
// review engine would leave them: the reviewer's execution names no run,
// its usage span names the run and the pass step's attempt.
func reviewLoopTrialRun(t *testing.T, db *store.Store, id, preset string) {
	t.Helper()
	ctx := context.Background()
	if err := db.CreateTask(ctx, store.Task{ID: "own-" + id, Title: "Review", Status: "Backlog", CreatedAt: "2026-12-01T00:00:00Z", UpdatedAt: "2026-12-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	e := workflowengine.Eval{Name: "review-presets", Kind: workflowengine.EvalPure, Subject: workflowengine.EvalSubject{Workflow: workflowengine.ReviewLoopWorkflowName}}
	variant, err := json.Marshal(RunVariantFor(&e, workflowengine.Variant{Name: preset, ReviewPreset: preset}))
	if err != nil {
		t.Fatal(err)
	}
	run := store.WorkflowRun{ID: id, WorkflowName: workflowengine.ReviewLoopWorkflowName, WorkflowTitle: "Review loop", DefinitionSource: "builtin:review-loop",
		DefinitionDigest: "sha256:loop", DefinitionJSON: "{}", InputsJSON: "{}", Status: "succeeded", TaskID: "own-" + id, TrialMode: store.TrialPure, VariantJSON: string(variant)}
	steps := []store.WorkflowStep{{RunID: id, Path: "open", StepID: "open", Title: "Open", ExecutorType: "github.pr.review.open", DefinitionJSON: "{}", Status: "pending"}}
	for pass := range 2 {
		path := fmt.Sprintf("review/%d/pass", pass)
		steps = append(steps, store.WorkflowStep{RunID: id, Path: path, StepID: "pass", Title: "Pass", ExecutorType: ReviewPassStepType, DefinitionJSON: "{}", Status: "pending", StepOrder: pass + 1})
	}
	if err := db.CreateWorkflowRun(ctx, run, steps); err != nil {
		t.Fatal(err)
	}
	for _, step := range steps {
		attempt := id + "-" + step.Path
		if err := db.StartWorkflowStepAttempt(ctx, store.WorkflowStepAttempt{ID: attempt, RunID: id, Path: step.Path, StepID: step.StepID, AttemptNumber: 1,
			ExecutorType: step.ExecutorType, TaskID: "own-" + id, Status: "running"}, "{}"); err != nil {
			t.Fatal(err)
		}
		if step.ExecutorType != ReviewPassStepType {
			continue
		}
		reviewer := "ex-" + attempt
		tier := ""
		if err := db.CreateExecution(ctx, store.Execution{ID: reviewer, Kind: store.ExecutionWorkflowAgent, Status: "running", AgentKind: "tool-r", LaunchTier: &tier, StartedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		if err := db.AddUsageSpan(ctx, store.UsageSpan{ExecutionID: reviewer, StartedAt: time.Now(), Role: "reviewer", RunID: id, AttemptID: attempt, StepPath: step.Path}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAReviewPresetVariantIsObservedThroughItsPassStepsReviewers(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	reviewLoopTrialRun(t, db, "wr-scoped", "scoped")
	got, err := ObserveRunVariant(context.Background(), db, "wr-scoped")
	if err != nil {
		t.Fatal(err)
	}
	if got.Executions != 2 || len(got.Agents) != 1 || got.Agents[0] != "tool-r" {
		t.Fatalf("observed = %+v; want the two reviewers", got)
	}
}

// The repository's review-presets eval: a trial of each preset, scored,
// gives a row for each preset with its trial counted.
func TestTheReviewPresetsScorecardShowsARowForEachPresetWithItsTrialsCounted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := storetest.New(t)
	loaded := workflowengine.LoadEvalFile(workflowengine.EvalLoad{}, filepath.Join("..", "..", ".legato", "evals", "review-presets.eval.yaml"))
	if loaded.Eval == nil {
		t.Fatalf("review-presets: %+v", loaded.Diagnostics)
	}
	for _, preset := range []string{"legato-v1", "scoped"} {
		run := "wr-" + preset
		reviewLoopTrialRun(t, db, run, preset)
		observed, err := ObserveRunVariant(ctx, db, run)
		if err != nil {
			t.Fatal(err)
		}
		pass, value := true, 1.0
		if _, err := db.PutEvalScore(ctx, store.EvalScore{RunID: run, ScorerName: "passes-to-approval", ScorerDigest: loaded.ScorerDigests["passes-to-approval"],
			ScorerKind: "check", EvalName: "review-presets", SubjectDigest: "sha256:loop", Status: "scored", Type: "pass", Value: &value, Pass: &pass,
			ObservedVariantJSON: mustJSON(observed)}); err != nil {
			t.Fatal(err)
		}
	}
	cards := NewEvalScorecards(db, EvalScorecardOptions{Evals: func(context.Context) []workflowengine.LoadedEval { return []workflowengine.LoadedEval{loaded} }})
	card, err := cards.Scorecard(ctx, "review-presets", EvalScorecardFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(card.NotCounted) != 0 {
		t.Fatalf("not counted: %+v", card.NotCounted)
	}
	for _, preset := range []string{"legato-v1", "scoped"} {
		row := rowOf(t, card, "tool-r · base · ? · preset "+preset)
		if row.Runs != 1 || len(row.Assigned) != 1 || row.Assigned[0] != preset {
			t.Fatalf("%s row = %+v", preset, row)
		}
		if cell := cellOf(t, row, "passes-to-approval"); cell.N != 1 || cell.Passed != 1 {
			t.Fatalf("%s cell = %+v", preset, cell)
		}
	}
}
