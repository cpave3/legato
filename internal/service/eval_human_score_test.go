package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// The operator's human score (LEG-915, spec LEG-905 § Scorers): one current
// score per run, step and scorer name, set and changed from the run page,
// earlier values kept as superseded, a label no longer declared shown stale.

func (f *scoringFixture) reader() *EvalScoreReader {
	return NewEvalScoreReader(f.db).WithEvals(f.scoring.opts.Evals)
}

// humanViews are a run's scores of one scorer as the route serves them.
func humanViews(t *testing.T, f *scoringFixture, runID, scorer string) []EvalScoreView {
	t.Helper()
	scores, err := f.reader().RunScores(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	var out []EvalScoreView
	for _, score := range scores.Scores {
		if score.ScorerName == scorer {
			out = append(out, score)
		}
	}
	return out
}

func onlyView(t *testing.T, views []EvalScoreView) EvalScoreView {
	t.Helper()
	if len(views) != 1 {
		t.Fatalf("%d scores, want 1: %+v", len(views), views)
	}
	return views[0]
}

func TestTheOperatorSetsAndChangesAHumanScoreAndTheEarlierIsKept(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newScoringFixture(t)
	bus := events.New()
	told := bus.Subscribe(events.EventEvalScoresChanged)
	attention := bus.Subscribe(events.EventAttentionChanged)
	f.scoring.opts.Bus = bus
	f.scoring.Sweep(ctx)
	view := f.run(t, "")
	f.scoring.Sweep(ctx)
	<-told

	waiting := onlyView(t, humanViews(t, f, view.Run.ID, "operator"))
	if waiting.Status != workflowengine.ScorePending || !slices.Equal(waiting.Choices, []string{"good", "bad"}) || waiting.Stale {
		t.Fatalf("before the operator scores: %+v", waiting)
	}

	set, err := f.scoring.SetHumanScore(ctx, HumanScore{RunID: view.Run.ID, Eval: "health", Scorer: "operator", Label: "good"})
	if err != nil {
		t.Fatal(err)
	}
	if set.Status != workflowengine.ScoreScored || set.Label != "good" || set.Pass == nil || !*set.Pass || set.By != "human" {
		t.Fatalf("set = %+v", set)
	}
	if p := scoresTold(t, told); !slices.Equal(p.RunIDs, []string{view.Run.ID}) || !slices.Equal(p.Evals, []string{"health"}) {
		t.Fatalf("told %+v", p)
	}

	if _, err := f.scoring.SetHumanScore(ctx, HumanScore{RunID: view.Run.ID, Eval: "health", Scorer: "operator", Label: "bad"}); err != nil {
		t.Fatal(err)
	}
	scoresTold(t, told)
	current := onlyView(t, humanViews(t, f, view.Run.ID, "operator"))
	if current.Label != "bad" || current.Pass == nil || *current.Pass || current.Status != workflowengine.ScoreScored {
		t.Fatalf("current = %+v", current)
	}
	if len(current.History) != 1 || current.History[0].Label != "good" || current.History[0].SupersededMs == 0 {
		t.Fatalf("history = %+v; want the earlier good, superseded", current.History)
	}
	// A sweep never writes over the operator's score.
	f.scoring.Sweep(ctx)
	if again := onlyView(t, humanViews(t, f, view.Run.ID, "operator")); again.Label != "bad" || again.ID != current.ID {
		t.Fatalf("after a sweep: %+v", again)
	}
	// Nor does a write that raced the operator's: a waiting row of the same
	// key leaves theirs.
	if err := f.scoring.Write(ctx, store.EvalScore{RunID: view.Run.ID, ScorerName: "operator", ScorerDigest: current.ScorerDigest,
		ScorerKind: "human", EvalName: "health", Status: workflowengine.ScorePending, Type: "label", Reason: "awaiting_human"}); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-told:
		t.Fatalf("a write kept out was told: %+v", ev)
	default:
	}
	if again := onlyView(t, humanViews(t, f, view.Run.ID, "operator")); again.Label != "bad" || again.Status != workflowengine.ScoreScored {
		t.Fatalf("a waiting row wrote over the operator's: %+v", again)
	}
	// Human scores never reach Attention.
	select {
	case ev := <-attention:
		t.Fatalf("a human score changed Attention: %+v", ev)
	default:
	}
}

func TestAHumanScoreSurvivesAScorerEditAndARemovedLabelShowsStale(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newScoringFixture(t)
	f.scoring.Sweep(ctx)
	view := f.run(t, "")
	f.scoring.Sweep(ctx)
	if _, err := f.scoring.SetHumanScore(ctx, HumanScore{RunID: view.Run.ID, Eval: "health", Scorer: "operator", Label: "bad"}); err != nil {
		t.Fatal(err)
	}

	f.writeEval(t, strings.Replace(scoredEval, "labels: [good, bad]", "labels: [good, mixed]", 1))
	f.scoring.Sweep(ctx)
	// An eval trial is always scored, so it gets a row at the new digest too.
	trial := f.run(t, store.TrialShadow)
	f.scoring.Sweep(ctx)

	kept := onlyView(t, humanViews(t, f, view.Run.ID, "operator"))
	if kept.Label != "bad" || !kept.Stale || !slices.Equal(kept.Choices, []string{"good", "mixed"}) {
		t.Fatalf("kept = %+v; want bad, stale, with the labels declared now", kept)
	}
	if _, err := f.scoring.SetHumanScore(ctx, HumanScore{RunID: view.Run.ID, Eval: "health", Scorer: "operator", Label: "mixed"}); err != nil {
		t.Fatal(err)
	}
	changed := onlyView(t, humanViews(t, f, view.Run.ID, "operator"))
	if changed.Label != "mixed" || changed.Stale || changed.Pass == nil || *changed.Pass || len(changed.History) != 1 {
		t.Fatalf("changed = %+v", changed)
	}
	if waiting := onlyView(t, humanViews(t, f, trial.Run.ID, "operator")); waiting.Status != workflowengine.ScorePending {
		t.Fatalf("the trial's human score = %+v", waiting)
	}
}

func TestAStepsHumanScoreIsOfOnePassAndOnlyDeclaredChoicesAreTaken(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newScoringFixture(t)
	f.writeEval(t, scoredEval+"  - { name: reviewer, kind: human, at: { step: record }, type: pass }\n")
	f.scoring.Sweep(ctx)
	view := f.run(t, "")
	f.scoring.Sweep(ctx)
	passes := humanViews(t, f, view.Run.ID, "reviewer")
	if len(passes) != 2 || !slices.Equal(passes[0].Choices, []string{"pass", "fail"}) {
		t.Fatalf("reviewer = %+v; want one per pass, choices pass and fail", passes)
	}
	first := passes[0]
	set, err := f.scoring.SetHumanScore(ctx, HumanScore{RunID: view.Run.ID, Eval: "health", Scorer: "reviewer", StepPath: first.StepPath, Label: "fail"})
	if err != nil {
		t.Fatal(err)
	}
	if set.Attempt != first.Attempt || set.Pass == nil || *set.Pass || set.Value == nil || *set.Value != 0 {
		t.Fatalf("set = %+v", set)
	}
	after := humanViews(t, f, view.Run.ID, "reviewer")
	if len(after) != 2 || after[0].Choice != "fail" || after[1].Status != workflowengine.ScorePending {
		t.Fatalf("after = %+v", after)
	}

	refused := []HumanScore{
		{RunID: view.Run.ID, Eval: "health", Scorer: "reviewer", StepPath: first.StepPath, Label: "maybe"},
		{RunID: view.Run.ID, Eval: "health", Scorer: "reviewer", StepPath: "check", Label: "pass"},
		{RunID: view.Run.ID, Eval: "health", Scorer: "reviewer", Label: "pass"},
		{RunID: view.Run.ID, Eval: "health", Scorer: "operator", StepPath: "check", Label: "good"},
		{RunID: view.Run.ID, Eval: "health", Scorer: "issues", StepPath: "check", Label: "pass"},
		{RunID: view.Run.ID, Eval: "health", Scorer: "nobody", Label: "good"},
		{RunID: view.Run.ID, Eval: "other", Scorer: "operator", Label: "good"},
	}
	for _, h := range refused {
		if _, err := f.scoring.SetHumanScore(ctx, h); !errors.Is(err, ErrHumanScoreRefused) {
			t.Errorf("%+v: err = %v; want refused", h, err)
		}
	}
	if _, err := f.scoring.SetHumanScore(ctx, HumanScore{RunID: "nope", Eval: "health", Scorer: "operator", Label: "good"}); !errors.Is(err, ErrTraceRunNotFound) {
		t.Errorf("an unknown run: err = %v", err)
	}
}
