package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// Re-scoring over history (LEG-913, spec LEG-905 § Scoring engine): the
// runs of a window, in the operator's local time, scored by the eval's
// scorers now; a scored row of the same digest is never replaced.

// auckland is a zone far from UTC, so a local day is not a UTC day.
var auckland = time.FixedZone("NZDT", 13*3600)

// endedAt sets when a seeded run ended.
func endedAt(t *testing.T, db *store.Store, runID string, at time.Time) {
	t.Helper()
	if _, err := db.DB().Exec(`UPDATE workflow_runs SET completed_at = ? WHERE id = ?`, at.UTC().Format("2006-01-02 15:04:05"), runID); err != nil {
		t.Fatal(err)
	}
}

// historyFixture is a month of seeded runs, ended before the eval was
// ever loaded, so none is scored by the sweep.
func historyFixture(t *testing.T) (*scoringFixture, []string) {
	t.Helper()
	f := newScoringFixture(t)
	f.scoring.opts.Location = auckland
	f.scoring.opts.Now = func() time.Time { return time.Date(2026, 12, 7, 9, 0, 0, 0, auckland) }
	var runs []string
	for _, at := range []time.Time{
		time.Date(2026, 11, 2, 8, 0, 0, 0, auckland),    // before the window
		time.Date(2026, 11, 30, 23, 30, 0, 0, auckland), // the window's last local day
		time.Date(2026, 11, 15, 12, 0, 0, 0, auckland),
		time.Date(2026, 12, 1, 0, 30, 0, 0, auckland), // a UTC November 30, a local December 1
	} {
		view := f.run(t, "")
		endedAt(t, f.db, view.Run.ID, at)
		runs = append(runs, view.Run.ID)
	}
	f.scoring.Sweep(context.Background())
	for _, run := range runs {
		if got := f.scores(t, run); len(got) != 0 {
			t.Fatalf("a run from before the load was scored: %+v", got)
		}
	}
	return f, runs
}

func TestAReScoreScoresTheRunsOfALocalWindowAndASecondChangesNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, runs := historyFixture(t)
	req := EvalRescoreRequest{Eval: "health", Since: "2026-11-10", Until: "2026-11-30"}

	plan, err := f.scoring.PreviewRescore(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	// Two runs (the 15th and the late 30th), seven scores each: issues,
	// two noted, posted, staged, quick and operator. No model scorer.
	if plan.Runs != 2 || plan.Scores != 14 || plan.Judgements != 0 || plan.Kept != 0 {
		t.Fatalf("plan = %+v", plan)
	}
	if plan.Since != "2026-11-10T00:00:00+13:00" || plan.Until != "2026-12-01T00:00:00+13:00" {
		t.Fatalf("window = %s to %s; want local days", plan.Since, plan.Until)
	}

	result, err := f.scoring.Rescore(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if result.Plan.Runs != plan.Runs || result.Plan.Scores != plan.Scores || result.Scored != 8 || result.Unknown != 2 || result.Pending != 4 {
		t.Fatalf("result = %+v", result)
	}
	for _, run := range []string{runs[1], runs[2]} {
		got := f.scores(t, run)
		issues := onlyScore(t, got, "issues")
		wantScored(t, issues, true, 2)
		if issues.By != "rescore" {
			t.Fatalf("issues by %q", issues.By)
		}
	}
	for _, run := range []string{runs[0], runs[3]} {
		if got := f.scores(t, run); len(got) != 0 {
			t.Fatalf("a run outside the window was scored: %+v", got)
		}
	}

	before := f.scores(t, runs[2])
	again, err := f.scoring.PreviewRescore(ctx, req)
	if err != nil || again.Scores != 0 || again.Kept != 14 || again.Runs != 2 {
		t.Fatalf("second plan = %+v, %v", again, err)
	}
	if _, err := f.scoring.Rescore(ctx, req); err != nil {
		t.Fatal(err)
	}
	after := f.scores(t, runs[2])
	for name, scores := range before {
		for i, score := range scores {
			if after[name][i].Tries != score.Tries || after[name][i].UpdatedMs != score.UpdatedMs {
				t.Fatalf("%s changed on a second re-score: %+v, was %+v", name, after[name][i], score)
			}
		}
	}

	// Unknown rows come again only with --retry-errors.
	retry, err := f.scoring.PreviewRescore(ctx, EvalRescoreRequest{Eval: "health", Since: "2026-11-10", Until: "2026-11-30", RetryErrors: true})
	if err != nil || retry.Scores != 2 {
		t.Fatalf("retry plan = %+v, %v", retry, err)
	}
}

func TestAReScoreOfOneScorerLeavesTheOthers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, runs := historyFixture(t)
	result, err := f.scoring.Rescore(ctx, EvalRescoreRequest{Eval: "health", Scorer: "posted"})
	if err != nil || result.Plan.Runs != 4 || result.Plan.Scores != 4 {
		t.Fatalf("result = %+v, %v", result, err)
	}
	if got := f.scores(t, runs[0]); len(got) != 1 || len(got["posted"]) != 1 {
		t.Fatalf("scores = %+v", got)
	}
}

func TestAReScoreRefusesWhatItCannotDo(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, _ := historyFixture(t)
	for _, c := range []struct {
		req  EvalRescoreRequest
		want error
	}{
		{EvalRescoreRequest{Eval: "nope"}, ErrEvalNotFound},
		{EvalRescoreRequest{Eval: "health", Scorer: "nope"}, ErrEvalRescoreRequest},
		{EvalRescoreRequest{Eval: "health", Since: "last tuesday"}, ErrEvalRescoreRequest},
		{EvalRescoreRequest{Eval: "health", Since: "2026-12-01", Until: "2026-11-01"}, ErrEvalRescoreRequest},
	} {
		if _, err := f.scoring.PreviewRescore(ctx, c.req); !errors.Is(err, c.want) {
			t.Errorf("%+v: %v; want %v", c.req, err, c.want)
		}
	}
}

func TestARunWhoseToolCallsAgedOutScoresUnknownPruned(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newScoringFixture(t)
	view := f.run(t, "")
	endedEarlier(t, f.db, view.Run.ID)
	var attempt store.WorkflowStepAttempt
	for _, a := range view.Attempts {
		if a.Path == "check" {
			attempt = a
		}
	}
	start, _ := parseStoreTime(attempt.StartedAt)
	if err := f.db.CreateExecution(ctx, store.Execution{ID: "ex-old", Kind: store.ExecutionWorkflowAgent, Status: store.ExecutionRunning, StartedAt: start,
		AgentKind: "fake", TaskID: view.Run.TaskID, WorkflowRunID: view.Run.ID, WorkflowAttemptID: attempt.ID}); err != nil {
		t.Fatal(err)
	}
	if err := f.db.RecordToolCapture(ctx, "ex-old", true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.BeginToolCapture(ctx, "ex-old", store.ToolCallSourceNative, start); err != nil {
		t.Fatal(err)
	}
	ms := start.UnixMilli()
	if err := f.db.UpsertToolCalls(ctx, []store.AgentToolCall{
		{ExecutionID: "ex-old", CallID: "c1", RawName: "mcp__legato__report_stage", Name: "legato/report_stage", MCPServer: "legato", StartedMs: &ms, EndedMs: &ms, Outcome: store.ToolCallOK},
	}); err != nil {
		t.Fatal(err)
	}
	// The retention passes.
	if err := f.db.PruneUsage(ctx, time.Now().Add(48*time.Hour), time.Now().Add(-365*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.scoring.Rescore(ctx, EvalRescoreRequest{Eval: "health", Scorer: "staged"}); err != nil {
		t.Fatal(err)
	}
	staged := onlyScore(t, f.scores(t, view.Run.ID), "staged")
	if staged.Status != workflowengine.ScoreUnknown || staged.Pass != nil || !strings.Contains(staged.Reason, "pruned") {
		t.Fatalf("staged = %+v", staged)
	}
}

func TestAReScoreOverBudgetLeavesTheRestPending(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, runs := historyFixture(t)
	var lifted []bool
	f.scoring.opts.Budget = func(_ context.Context, req EvalScoreRequest, overBudget bool) (bool, string) {
		lifted = append(lifted, overBudget)
		return req.Run.ID != runs[2], "budget"
	}
	if _, err := f.scoring.Rescore(ctx, EvalRescoreRequest{Eval: "health", Scorer: "posted", OverBudget: true}); err != nil {
		t.Fatal(err)
	}
	if posted := onlyScore(t, f.scores(t, runs[2]), "posted"); posted.Status != workflowengine.ScorePending || posted.Reason != "budget" {
		t.Fatalf("posted = %+v", posted)
	}
	wantScored(t, onlyScore(t, f.scores(t, runs[0]), "posted"), true, 1)
	if len(lifted) == 0 || !lifted[0] {
		t.Fatalf("--over-budget did not reach the budget: %v", lifted)
	}
}

// A re-score tells of what it wrote once, as every score write is told
// (LEG-934), so other processes' web clients see it without a reload; a
// second re-score, which writes nothing, tells nothing.
func TestAReScoreTellsOfTheScoresItWrote(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, runs := historyFixture(t)
	var told []events.EvalScoresChangedPayload
	f.scoring.opts.Tell = func(p events.EvalScoresChangedPayload) { told = append(told, p) }
	req := EvalRescoreRequest{Eval: "health", Since: "2026-11-10", Until: "2026-11-30"}
	if _, err := f.scoring.Rescore(ctx, req); err != nil {
		t.Fatal(err)
	}
	want := []string{runs[1], runs[2]}
	slices.Sort(want)
	if len(told) != 1 || !slices.Equal(told[0].RunIDs, want) || !slices.Equal(told[0].Evals, []string{"health"}) {
		t.Fatalf("told = %+v; want one message naming %v", told, want)
	}
	if _, err := f.scoring.Rescore(ctx, req); err != nil {
		t.Fatal(err)
	}
	if len(told) != 1 {
		t.Fatalf("a re-score that wrote nothing told %+v", told[1:])
	}
}
