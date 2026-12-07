package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// Scoring live runs (LEG-912, spec LEG-905): a run of the subject that ends
// after a live eval was loaded gets its scores without being asked.

const scoredWorkflow = `schema_version: 2
name: health
title: Health
outputs:
  posted: {type: boolean, value: true}
steps:
  - id: check
    type: agent.run
    with: {prompt: check}
    outputs:
      issues: {type: json}
  - id: each
    loop: {over: "${{ steps.check.outputs.issues }}"}
    steps:
      - id: record
        type: agent.run
        with: {prompt: record}
        outputs:
          note: {type: string}
  - id: post
    type: chat.message.send
    with: {bot: slack, channel: C1, text: "*2 issues*"}
`

const scoredEval = `name: health
kind: live
subject: { workflow: health }
scorers:
  - { name: issues, kind: check, at: { step: check }, type: amount, unit: count, check: { count: { of: outputs.issues, at_least: 1 } } }
  - { name: noted, kind: check, at: { step: record }, type: pass, check: { field: outputs.note, empty: false } }
  - { name: posted, kind: check, at: run, type: pass, check: { field: "steps.post.effects[0].payload.text", equals: "*2 issues*" } }
  - { name: staged, kind: trace, at: { step: check }, type: pass, check: { count: { tool: legato/report_stage, at_least: 1 } } }
  - { name: quick, kind: threshold, at: run, type: amount, unit: s, metric: trace.wall_s, threshold: { lt: 3600 } }
  - { name: operator, kind: human, at: run, type: label, labels: [good, bad], pass_labels: [good] }
`

type scoringFixture struct {
	db         *store.Store
	workflows  *WorkflowService
	scoring    *EvalScoring
	definition *workflowengine.Definition
	evals      string
	agents     *byStepExecutor
}

func newScoringFixture(t *testing.T) *scoringFixture {
	t.Helper()
	agents := &byStepExecutor{typeName: "agent.run", failures: map[string][]error{}, outputs: map[string]map[string]any{
		"check":  {"issues": []any{"a", "b"}},
		"record": {"note": "seen"},
	}}
	chat := &byStepExecutor{typeName: ChatSendStepType, failures: map[string][]error{}, outputs: map[string]map[string]any{"post": {"message_id": "m1"}}}
	workflows, db := controlService(t, agents, chat)
	definition := parseControlWorkflow(t, scoredWorkflow)
	f := &scoringFixture{db: db, workflows: workflows, definition: definition, evals: t.TempDir(), agents: agents}
	f.writeEval(t, scoredEval)
	f.scoring = NewEvalScoring(db, EvalScoringOptions{Evals: func(context.Context) []workflowengine.LoadedEval {
		return workflowengine.LoadEvals(workflowengine.EvalLoad{
			Folders:   []workflowengine.Folder{{ID: workflowengine.XDGEvalFolder, Path: f.evals}},
			Workflows: []*workflowengine.Definition{f.definition},
		})
	}})
	return f
}

func (f *scoringFixture) writeEval(t *testing.T, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.evals, "health.eval.yaml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// run starts a run of the subject and returns it ended.
func (f *scoringFixture) run(t *testing.T, trial string) *store.WorkflowRunView {
	t.Helper()
	ctx := context.Background()
	var view *store.WorkflowRunView
	var err error
	if trial == "" {
		view, err = f.workflows.Start(ctx, f.definition, nil)
	} else {
		view, err = f.workflows.StartTrial(ctx, f.definition, nil, trial)
	}
	if err != nil {
		t.Fatal(err)
	}
	if view.Run.Status != "succeeded" && view.Run.Status != "failed" {
		t.Fatalf("run is %s, not ended", view.Run.Status)
	}
	return view
}

func (f *scoringFixture) scores(t *testing.T, runID string) map[string][]store.EvalScore {
	t.Helper()
	scores, err := f.scoring.ScoresOf(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]store.EvalScore{}
	for _, score := range scores {
		out[score.ScorerName] = append(out[score.ScorerName], score)
	}
	return out
}

func onlyScore(t *testing.T, scores map[string][]store.EvalScore, name string) store.EvalScore {
	t.Helper()
	if len(scores[name]) != 1 {
		t.Fatalf("%s has %d scores, want 1: %+v", name, len(scores[name]), scores[name])
	}
	return scores[name][0]
}

func wantScored(t *testing.T, score store.EvalScore, pass bool, value float64) {
	t.Helper()
	if score.Status != workflowengine.ScoreScored || score.Pass == nil || *score.Pass != pass || score.Value == nil || *score.Value != value {
		t.Fatalf("%s = %s pass %v value %v (%s); want scored, pass %v, value %v", score.ScorerName, score.Status, score.Pass, score.Value, score.Reason, pass, value)
	}
}

// endedEarlier moves a run's end an hour back, before any load.
func endedEarlier(t *testing.T, db *store.Store, runID string) {
	t.Helper()
	at := time.Now().Add(-time.Hour).UTC().Format("2006-01-02 15:04:05")
	if _, err := db.DB().Exec(`UPDATE workflow_runs SET completed_at = ? WHERE id = ?`, at, runID); err != nil {
		t.Fatal(err)
	}
}

func TestARunEndingAfterALiveEvalWasLoadedIsScoredAndAnEarlierOneIsNot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newScoringFixture(t)
	earlier := f.run(t, "")
	endedEarlier(t, f.db, earlier.Run.ID)
	f.scoring.Sweep(ctx) // loads the eval

	// The run-ended listener scores a run as it ends.
	f.workflows.OnRunEnded(f.scoring)
	later := f.run(t, "")
	f.workflows.SweepEndedRuns(ctx)
	f.scoring.RunEnded(ctx, WorkflowRunEnd{RunID: later.Run.ID, Status: later.Run.Status})

	if got := f.scores(t, earlier.Run.ID); len(got) != 0 {
		t.Fatalf("a run that ended before the load was scored: %+v", got)
	}
	got := f.scores(t, later.Run.ID)
	wantScored(t, onlyScore(t, got, "issues"), true, 2)
	if score := onlyScore(t, got, "issues"); score.StepPath != "check" || score.Attempt != 1 || score.SubjectDigest != later.Run.DefinitionDigest || score.ObservedVariantJSON == "" {
		t.Fatalf("issues score = %+v", score)
	}
	// A loop step gives one score per pass.
	if noted := got["noted"]; len(noted) != 2 || noted[0].StepPath == noted[1].StepPath {
		t.Fatalf("noted = %+v; want one per pass", noted)
	}
	for _, score := range got["noted"] {
		wantScored(t, score, true, 1)
	}
	// A real run's effect is what its step was given.
	wantScored(t, onlyScore(t, got, "posted"), true, 1)
	// No agent, so no tool calls: unknown, never a fail.
	if staged := onlyScore(t, got, "staged"); staged.Status != workflowengine.ScoreUnknown || staged.Pass != nil || !strings.Contains(staged.Reason, "no_agent") {
		t.Fatalf("staged = %+v", staged)
	}
	// A threshold waits for the token capture; a human score for the
	// operator.
	if quick := onlyScore(t, got, "quick"); quick.Status != workflowengine.ScorePending || quick.Reason != EvalAwaitingTokenCapture || quick.PendingSinceMs == nil {
		t.Fatalf("quick = %+v", quick)
	}
	if operator := onlyScore(t, got, "operator"); operator.Status != workflowengine.ScorePending {
		t.Fatalf("operator = %+v", operator)
	}

	// The next token capture pass, then the sweep, scores the threshold.
	if err := f.db.MarkTokenUsagePass(ctx, time.Now().Add(2*time.Second).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	f.scoring.Sweep(ctx)
	got = f.scores(t, later.Run.ID)
	quick := onlyScore(t, got, "quick")
	if quick.Status != workflowengine.ScoreScored || quick.Pass == nil || !*quick.Pass || !strings.Contains(quick.CoverageJSON, "trace.wall_s") {
		t.Fatalf("quick = %+v", quick)
	}
	if operator := onlyScore(t, got, "operator"); operator.Status != workflowengine.ScorePending || operator.Tries != 1 {
		t.Fatalf("a pending human score was written again: %+v", operator)
	}
	// A second sweep changes nothing.
	f.scoring.Sweep(ctx)
	if again := onlyScore(t, f.scores(t, later.Run.ID), "issues"); again.Tries != 1 {
		t.Fatalf("issues was scored again: %+v", again)
	}
}

func TestATraceScorerCountsTheToolCallsOfTheStepsAttempt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newScoringFixture(t)
	f.scoring.Sweep(ctx)
	f.workflows.OnRunEnded(f.scoring)
	// The scores come once the attempt's agent is known.
	f.scoring.opts.Owner = func() bool { return false }
	view := f.run(t, "")
	f.scoring.opts.Owner = nil
	var attempt store.WorkflowStepAttempt
	for _, a := range view.Attempts {
		if a.Path == "check" {
			attempt = a
		}
	}
	start, _ := parseStoreTime(attempt.StartedAt)
	if err := f.db.CreateExecution(ctx, store.Execution{ID: "ex-check", Kind: store.ExecutionWorkflowAgent, Status: store.ExecutionRunning, StartedAt: start,
		AgentKind: "fake", TaskID: view.Run.TaskID, WorkflowRunID: view.Run.ID, WorkflowAttemptID: attempt.ID}); err != nil {
		t.Fatal(err)
	}
	if err := f.db.RecordToolCapture(ctx, "ex-check", true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.BeginToolCapture(ctx, "ex-check", store.ToolCallSourceNative, start); err != nil {
		t.Fatal(err)
	}
	ms := start.UnixMilli()
	if err := f.db.UpsertToolCalls(ctx, []store.AgentToolCall{
		{ExecutionID: "ex-check", CallID: "c1", RawName: "mcp__legato__report_stage", Name: "legato/report_stage", MCPServer: "legato", StartedMs: &ms, EndedMs: &ms, Outcome: store.ToolCallOK},
	}); err != nil {
		t.Fatal(err)
	}
	f.scoring.Sweep(ctx)
	staged := onlyScore(t, f.scores(t, view.Run.ID), "staged")
	wantScored(t, staged, true, 1)
	if !strings.Contains(staged.EvidenceJSON, "ex-check") || !strings.Contains(staged.CoverageJSON, `"captured"`) {
		t.Fatalf("staged evidence %s coverage %s", staged.EvidenceJSON, staged.CoverageJSON)
	}
}

func TestACountOverPartialToolCallsIsUnknownUnlessTheKnownCallsSettleIt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newScoringFixture(t)
	f.writeEval(t, strings.Replace(scoredEval, "  - { name: quick", "  - { name: reeve, kind: trace, at: { step: check }, type: pass, check: { count: { tool: legato/message_reeve, at_least: 1 } } }\n  - { name: quick", 1))
	f.scoring.Sweep(ctx)
	f.workflows.OnRunEnded(f.scoring)
	f.scoring.opts.Owner = func() bool { return false }
	view := f.run(t, "")
	f.scoring.opts.Owner = nil
	var attempt store.WorkflowStepAttempt
	for _, a := range view.Attempts {
		if a.Path == "check" {
			attempt = a
		}
	}
	start, _ := parseStoreTime(attempt.StartedAt)
	if err := f.db.CreateExecution(ctx, store.Execution{ID: "ex-check", Kind: store.ExecutionWorkflowAgent, Status: store.ExecutionRunning, StartedAt: start,
		AgentKind: "fake", TaskID: view.Run.TaskID, WorkflowRunID: view.Run.ID, WorkflowAttemptID: attempt.ID}); err != nil {
		t.Fatal(err)
	}
	if err := f.db.RecordToolCapture(ctx, "ex-check", true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.BeginToolCapture(ctx, "ex-check", store.ToolCallSourceNative, start); err != nil {
		t.Fatal(err)
	}
	if err := f.db.MarkToolCapturePartial(ctx, "ex-check", "ring_overflow"); err != nil {
		t.Fatal(err)
	}
	ms := start.UnixMilli()
	if err := f.db.UpsertToolCalls(ctx, []store.AgentToolCall{
		{ExecutionID: "ex-check", CallID: "c1", RawName: "mcp__legato__report_stage", Name: "legato/report_stage", MCPServer: "legato", StartedMs: &ms, EndedMs: &ms, Outcome: store.ToolCallOK},
	}); err != nil {
		t.Fatal(err)
	}
	f.scoring.Sweep(ctx)
	got := f.scores(t, view.Run.ID)
	// One call seen settles at_least 1.
	wantScored(t, onlyScore(t, got, "staged"), true, 1)
	// A tool not among the calls kept may be among those lost: unknown.
	if reeve := onlyScore(t, got, "reeve"); reeve.Status != workflowengine.ScoreUnknown || reeve.Pass != nil || !strings.Contains(reeve.Reason, "ring_overflow") {
		t.Fatalf("reeve = %+v", reeve)
	}
}

func TestACheckOverAStepsEffectsReadsTheCapturedEffectOfAShadow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newScoringFixture(t)
	f.scoring.Sweep(ctx)
	shadow := f.run(t, store.TrialShadow)
	f.scoring.Sweep(ctx)
	posted := onlyScore(t, f.scores(t, shadow.Run.ID), "posted")
	wantScored(t, posted, true, 1)
	effects, err := f.db.ListCapturedWorkflowStepEffects(ctx, shadow.Run.ID)
	if err != nil || len(effects) != 1 {
		t.Fatalf("captured = %+v, %v", effects, err)
	}
}

func TestEditingAScorerStartsANewDigestAndKeepsTheOlderScores(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newScoringFixture(t)
	f.scoring.Sweep(ctx)
	first := f.run(t, "")
	f.scoring.Sweep(ctx)
	before := onlyScore(t, f.scores(t, first.Run.ID), "issues")
	endedEarlier(t, f.db, first.Run.ID) // before the edited scorer's load

	f.writeEval(t, strings.Replace(scoredEval, "at_least: 1", "at_least: 3", 1))
	f.scoring.Sweep(ctx)
	second := f.run(t, "")
	f.scoring.Sweep(ctx)

	if kept := onlyScore(t, f.scores(t, first.Run.ID), "issues"); kept.ScorerDigest != before.ScorerDigest || kept.ID != before.ID {
		t.Fatalf("the older score changed: %+v, was %+v", kept, before)
	}
	after := onlyScore(t, f.scores(t, second.Run.ID), "issues")
	if after.ScorerDigest == before.ScorerDigest {
		t.Fatal("an edited scorer kept its digest")
	}
	wantScored(t, after, false, 2)
}

func TestATimeoutIsRetriedOnceByTheSweep(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newScoringFixture(t)
	calls := 0
	f.scoring.SetKind(workflowengine.ScorerKindCheck, func(_ context.Context, req EvalScoreRequest) workflowengine.ScoreOutcome {
		if req.Scorer.Name != "posted" {
			return workflowengine.ScoreScorer(req.Scorer, req.Input)
		}
		calls++
		return workflowengine.ScoreOutcome{Status: workflowengine.ScoreError, Code: workflowengine.ScoreErrorTimeout, Reason: "slow"}
	})
	f.scoring.Sweep(ctx)
	view := f.run(t, "")
	for range 4 {
		f.scoring.Sweep(ctx)
	}
	posted := onlyScore(t, f.scores(t, view.Run.ID), "posted")
	if calls != 2 || posted.Status != workflowengine.ScoreError || posted.Tries != 2 || posted.Pass != nil {
		t.Fatalf("scored %d times: %+v", calls, posted)
	}
}

func TestARunFailedForAnInfraReasonScoresUnknown(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newScoringFixture(t)
	f.agents.failures["check"] = []error{&WorkflowStepError{Code: "spawn_refused", Message: "no room"}}
	f.scoring.Sweep(ctx)
	view := f.run(t, "")
	f.scoring.Sweep(ctx)
	got := f.scores(t, view.Run.ID)
	if issues := onlyScore(t, got, "issues"); issues.Status != workflowengine.ScoreUnknown || !strings.Contains(issues.Reason, "infra") {
		t.Fatalf("issues = %+v", issues)
	}
	if noted := onlyScore(t, got, "noted"); noted.Status != workflowengine.ScoreSkipped || noted.Reason != EvalStepNotRun {
		t.Fatalf("noted = %+v", noted)
	}
}
