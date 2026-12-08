package service

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// Scores reach every process (LEG-934): each write of scores is told here,
// on the bus, and to the other processes, naming the runs and evals.

func scoresTold(t *testing.T, ch <-chan events.Event) events.EvalScoresChangedPayload {
	t.Helper()
	select {
	case ev := <-ch:
		p, ok := ev.Payload.(events.EvalScoresChangedPayload)
		if !ok {
			t.Fatalf("payload = %T", ev.Payload)
		}
		return p
	case <-time.After(5 * time.Second):
		t.Fatal("no EventEvalScoresChanged")
	}
	return events.EvalScoresChangedPayload{}
}

func TestEachWriteOfScoresIsToldOnTheBusAndToTheOtherProcesses(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newScoringFixture(t)
	bus := events.New()
	heard := bus.Subscribe(events.EventEvalScoresChanged)
	var told []events.EvalScoresChangedPayload
	f.scoring.opts.Bus = bus
	f.scoring.opts.Tell = func(p events.EvalScoresChangedPayload) { told = append(told, p) }

	f.scoring.Sweep(ctx) // loads the eval; nothing to score
	if len(told) != 0 || len(heard) != 0 {
		t.Fatalf("a sweep that wrote nothing was told: %+v", told)
	}

	view := f.run(t, "")
	f.scoring.RunEnded(ctx, WorkflowRunEnd{RunID: view.Run.ID, Status: view.Run.Status})
	p := scoresTold(t, heard)
	if !slices.Equal(p.RunIDs, []string{view.Run.ID}) || !slices.Equal(p.Evals, []string{"health"}) || p.Resync {
		t.Fatalf("told %+v; want run %s of eval health", p, view.Run.ID)
	}
	if len(told) != 1 || !slices.Equal(told[0].RunIDs, p.RunIDs) {
		t.Fatalf("other processes were told %+v", told)
	}
	// Scores written once are not told again by a sweep that writes none.
	f.scoring.Sweep(ctx)
	if len(told) != 1 || len(heard) != 0 {
		t.Fatalf("a sweep that wrote nothing was told: %+v", told)
	}

	// Writes from elsewhere (a human score, a model judge, a re-score) go
	// through Write and are told the same way.
	label := "good"
	err := f.scoring.Write(ctx, store.EvalScore{RunID: view.Run.ID, ScorerName: "operator", ScorerDigest: "d", ScorerKind: "human",
		EvalName: "health", Status: workflowengine.ScoreScored, Type: "label", Label: label, By: "human"})
	if err != nil {
		t.Fatal(err)
	}
	if p := scoresTold(t, heard); !slices.Equal(p.RunIDs, []string{view.Run.ID}) || !slices.Equal(p.Evals, []string{"health"}) {
		t.Fatalf("a write told %+v", p)
	}
	// What changed without a write here (scores superseded) is told with
	// Changed.
	f.scoring.Changed(events.EvalScoresChangedPayload{Evals: []string{"health"}, RunIDs: []string{"b", "a", "a"}})
	if p := scoresTold(t, heard); !slices.Equal(p.RunIDs, []string{"a", "b"}) {
		t.Fatalf("changed told %+v; want the runs sorted once each", p)
	}
}

func TestScoresOfMoreRunsThanAMessageNamesAreToldAsAResync(t *testing.T) {
	t.Parallel()
	ids := make([]string, EvalScoreRunsNamed+1)
	for i := range ids {
		ids[i] = string(rune('a'+i%26)) + string(rune('a'+i/26%26)) + string(rune('a'+i/676))
	}
	p := LimitEvalScores(events.EvalScoresChangedPayload{RunIDs: ids, Evals: []string{"health"}})
	if !p.Resync || len(p.RunIDs) != 0 || !slices.Equal(p.Evals, []string{"health"}) {
		t.Fatalf("limited = resync %v, %d runs, evals %v", p.Resync, len(p.RunIDs), p.Evals)
	}
}

func TestARunsScoresAreReadWithTheirCoverageEvidenceAndObservedVariant(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newScoringFixture(t)
	f.scoring.Sweep(ctx)
	view := f.run(t, "")
	f.scoring.RunEnded(ctx, WorkflowRunEnd{RunID: view.Run.ID, Status: view.Run.Status})
	if err := f.db.MarkTokenUsagePass(ctx, time.Now().Add(2*time.Second).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	f.scoring.Sweep(ctx)

	reader := NewEvalScoreReader(f.db)
	got, err := reader.RunScores(ctx, view.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.RunID != view.Run.ID || len(got.Scores) != 7 {
		t.Fatalf("run scores = %s with %d scores; want 7 (noted twice)", got.RunID, len(got.Scores))
	}
	byName := map[string]EvalScoreView{}
	for _, score := range got.Scores {
		byName[score.ScorerName] = score
	}
	quick := byName["quick"]
	if quick.Status != workflowengine.ScoreScored || quick.Coverage["trace.wall_s"].State != CoverageCaptured {
		t.Fatalf("quick = %+v; want scored with trace.wall_s captured", quick)
	}
	if issues := byName["issues"]; issues.Evidence["run"] != view.Run.ID || issues.Evidence["attempt"] == nil || issues.ObservedVariant == nil {
		t.Fatalf("issues = evidence %v, observed variant %v", issues.Evidence, issues.ObservedVariant)
	}

	if _, err := reader.RunScores(ctx, "nope"); !errors.Is(err, ErrTraceRunNotFound) {
		t.Fatalf("an unknown run: %v", err)
	}
	empty := f.run(t, "")
	if none, err := reader.RunScores(ctx, empty.Run.ID); err != nil || none.Scores == nil || len(none.Scores) != 0 {
		t.Fatalf("a run with no scores = %+v, %v; want an empty list", none, err)
	}
}

func TestAScoreKeptOverAScoredRowIsNeitherWrittenNorTold(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newScoringFixture(t)
	var told []events.EvalScoresChangedPayload
	f.scoring.opts.Tell = func(p events.EvalScoresChangedPayload) { told = append(told, p) }
	view := f.run(t, "")
	pass, fail, one, zero := true, false, 1.0, 0.0
	score := store.EvalScore{RunID: view.Run.ID, ScorerName: "noted", ScorerDigest: "d", ScorerKind: "check", EvalName: "health",
		Status: workflowengine.ScoreScored, Type: "pass", Value: &one, Pass: &pass}
	if err := f.scoring.Write(ctx, score); err != nil {
		t.Fatal(err)
	}
	// Another scorer of the same digest raced it: its score is kept out.
	score.Value, score.Pass = &zero, &fail
	if err := f.scoring.Write(ctx, score); err != nil {
		t.Fatal(err)
	}
	if len(told) != 1 {
		t.Fatalf("told %d times, want once: %+v", len(told), told)
	}
	got := onlyScore(t, f.scores(t, view.Run.ID), "noted")
	wantScored(t, got, true, 1)
}
