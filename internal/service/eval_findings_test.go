package service

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// Review precision by the operator (LEG-1090): a trial's captured review
// findings, each marked real or false by the operator; a precision scorer
// scores real ÷ marked once every finding in its scope is marked, and waits
// while any is not.

const precisionEval = scoredEval +
	"  - { name: precision, kind: human, at: run, type: ratio, findings: review, threshold: { gte: 0.5 } }\n" +
	"  - { name: post-precision, kind: human, at: { step: post }, type: ratio, findings: review }\n"

// captureReview records a captured review on the run's step, as the capture
// publisher does, with one finding per title.
func captureReview(t *testing.T, db *store.Store, runID, path string, pr int, marker string, titles ...string) {
	t.Helper()
	findings := make([]map[string]any, len(titles))
	for i, title := range titles {
		findings[i] = map[string]any{"title": title, "body": "why " + title, "path": "main.go", "line": 10 + i}
	}
	payload, err := json.Marshal(map[string]any{"pr": pr, "event": "REQUEST_CHANGES", "findings": findings, "marker": marker})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.CaptureWorkflowStepEffect(context.Background(), store.WorkflowStepEffect{RunID: runID, Path: path, AttemptID: "a1",
		Effect: ReviewEffectReview + ":" + strconv.Itoa(pr) + ":" + marker, Provider: "github", Key: marker, Payload: string(payload)}); err != nil {
		t.Fatal(err)
	}
}

func precisionFixture(t *testing.T) (*scoringFixture, *store.WorkflowRunView) {
	t.Helper()
	f := newScoringFixture(t)
	f.writeEval(t, precisionEval)
	f.scoring.Sweep(context.Background())
	view := f.run(t, "")
	captureReview(t, f.db, view.Run.ID, "check", 1, "m1", "nil map", "race", "off by one")
	captureReview(t, f.db, view.Run.ID, "check", 2, "m2", "style nit")
	f.scoring.Sweep(context.Background())
	return f, view
}

func precisionView(t *testing.T, f *scoringFixture, runID, scorer string) EvalScoreView {
	t.Helper()
	return onlyView(t, humanViews(t, f, runID, scorer))
}

func TestMarkingThreeRealAndOneFalseGivesAPrecisionOfThreeQuarters(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, view := precisionFixture(t)

	waiting := precisionView(t, f, view.Run.ID, "precision")
	if waiting.Status != workflowengine.ScorePending || waiting.Reason != "awaiting_human" || !waiting.MarksFindings || len(waiting.Findings) != 4 || waiting.Stale {
		t.Fatalf("before marking: %+v", waiting)
	}
	if got := waiting.Findings[0]; got.Title != "nil map" || got.PR != 1 || got.Path != "main.go" || got.Line != 10 || got.Mark != "" || got.Digest == "" {
		t.Fatalf("first finding = %+v", got)
	}

	marks := []string{store.FindingReal, store.FindingReal, store.FindingFalse, store.FindingReal}
	for i, finding := range waiting.Findings {
		if _, err := f.scoring.MarkFinding(ctx, FindingMark{RunID: view.Run.ID, StepPath: finding.StepPath, Effect: finding.Effect,
			Index: finding.Index, Digest: finding.Digest, Mark: marks[i]}); err != nil {
			t.Fatal(err)
		}
		if i < len(marks)-1 {
			if pending := precisionView(t, f, view.Run.ID, "precision"); pending.Status != workflowengine.ScorePending {
				t.Fatalf("after %d of 4 marks: %+v; want pending while a finding is unmarked", i+1, pending)
			}
		}
	}

	scored := precisionView(t, f, view.Run.ID, "precision")
	if scored.Status != workflowengine.ScoreScored || scored.Value == nil || *scored.Value != 0.75 || scored.Pass == nil || !*scored.Pass || scored.By != store.ScoredByHuman || scored.Stale {
		t.Fatalf("scored = %+v", scored)
	}
	if scored.Findings[2].Mark != store.FindingFalse || scored.Findings[3].Mark != store.FindingReal {
		t.Fatalf("findings = %+v", scored.Findings)
	}

	card, err := NewEvalScorecards(f.db, EvalScorecardOptions{Evals: f.scoring.opts.Evals}).Scorecard(ctx, "health", EvalScorecardFilter{})
	if err != nil {
		t.Fatal(err)
	}
	cell := scorecardCell(t, card.Totals, "precision")
	if cell.N != 1 || cell.Mean == nil || *cell.Mean != 0.75 || cell.Passed != 1 {
		t.Fatalf("scorecard cell = %+v", cell)
	}

	// A sweep never writes over it, and a changed mark scores again with
	// the earlier score kept.
	f.scoring.Sweep(ctx)
	if _, err := f.scoring.MarkFinding(ctx, FindingMark{RunID: view.Run.ID, StepPath: "check", Effect: scored.Findings[2].Effect, Index: 2, Mark: store.FindingReal}); err != nil {
		t.Fatal(err)
	}
	again := precisionView(t, f, view.Run.ID, "precision")
	if again.Value == nil || *again.Value != 1 || len(again.History) != 1 || again.History[0].Value == nil || *again.History[0].Value != 0.75 {
		t.Fatalf("after changing a mark: %+v", again)
	}
}

func TestAPrecisionScorerWithNoFindingsInItsScopeIsUnknown(t *testing.T) {
	t.Parallel()
	f, view := precisionFixture(t)
	score := precisionView(t, f, view.Run.ID, "post-precision")
	if score.Status != workflowengine.ScoreUnknown || score.Reason != EvalNoFindings || len(score.Findings) != 0 {
		t.Fatalf("post-precision = %+v; want unknown, no findings", score)
	}
}

func TestAFindingMarkIsRefusedWhenItNamesNoFindingOrAChangedOne(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, view := precisionFixture(t)
	finding := precisionView(t, f, view.Run.ID, "precision").Findings[0]
	cases := map[string]FindingMark{
		"no such finding": {RunID: view.Run.ID, StepPath: "check", Effect: finding.Effect, Index: 9, Mark: store.FindingReal},
		"changed":         {RunID: view.Run.ID, StepPath: "check", Effect: finding.Effect, Index: 0, Digest: "sha256:old", Mark: store.FindingReal},
		"bad mark":        {RunID: view.Run.ID, StepPath: "check", Effect: finding.Effect, Index: 0, Mark: "maybe"},
	}
	for name, mark := range cases {
		if _, err := f.scoring.MarkFinding(ctx, mark); !errors.Is(err, ErrFindingMarkRefused) {
			t.Fatalf("%s: err = %v; want refused", name, err)
		}
	}
	if _, err := f.scoring.MarkFinding(ctx, FindingMark{RunID: "wr-none", Mark: store.FindingReal}); !errors.Is(err, ErrTraceRunNotFound) {
		t.Fatalf("unknown run: err = %v", err)
	}
}

func TestAFindingRecapturedDifferentlyIsUnmarkedAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, view := precisionFixture(t)
	finding := precisionView(t, f, view.Run.ID, "precision").Findings[3]
	if _, err := f.scoring.MarkFinding(ctx, FindingMark{RunID: view.Run.ID, StepPath: "check", Effect: finding.Effect, Index: 0, Mark: store.FindingReal}); err != nil {
		t.Fatal(err)
	}
	captureReview(t, f.db, view.Run.ID, "check", 2, "m2", "a different nit")
	if again := precisionView(t, f, view.Run.ID, "precision").Findings[3]; again.Mark != "" || again.Title != "a different nit" {
		t.Fatalf("recaptured finding = %+v; want it unmarked", again)
	}
}

func scorecardCell(t *testing.T, row ScorecardRow, scorer string) ScorecardCell {
	t.Helper()
	for _, cell := range row.Cells {
		if cell.Scorer == scorer {
			return cell
		}
	}
	t.Fatalf("no cell for %s in %+v", scorer, row.Cells)
	return ScorecardCell{}
}

// markAll marks every finding of the precision scorer's scope, in order.
func markAll(t *testing.T, f *scoringFixture, runID string, marks ...string) {
	t.Helper()
	for i, finding := range precisionView(t, f, runID, "precision").Findings {
		if _, err := f.scoring.MarkFinding(context.Background(), FindingMark{RunID: runID, StepPath: finding.StepPath, Effect: finding.Effect,
			Index: finding.Index, Digest: finding.Digest, Mark: marks[i]}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAPrecisionScoreIsSupersededWhenItsFindingsAreCapturedAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, view := precisionFixture(t)
	markAll(t, f, view.Run.ID, store.FindingReal, store.FindingReal, store.FindingFalse, store.FindingReal)
	if scored := precisionView(t, f, view.Run.ID, "precision"); scored.Status != workflowengine.ScoreScored {
		t.Fatalf("before the recapture: %+v", scored)
	}

	captureReview(t, f.db, view.Run.ID, "check", 2, "m2", "a different nit")
	f.scoring.Sweep(ctx)
	waiting := precisionView(t, f, view.Run.ID, "precision")
	if waiting.Status != workflowengine.ScorePending || waiting.Reason != "awaiting_human" || waiting.Value != nil {
		t.Fatalf("after the recapture: %+v; want pending again", waiting)
	}
	if len(waiting.History) != 1 || waiting.History[0].Value == nil || *waiting.History[0].Value != 0.75 {
		t.Fatalf("history = %+v; want the earlier 0.75 kept", waiting.History)
	}

	recaptured := waiting.Findings[3]
	if _, err := f.scoring.MarkFinding(ctx, FindingMark{RunID: view.Run.ID, StepPath: recaptured.StepPath, Effect: recaptured.Effect,
		Index: recaptured.Index, Digest: recaptured.Digest, Mark: store.FindingFalse}); err != nil {
		t.Fatal(err)
	}
	if again := precisionView(t, f, view.Run.ID, "precision"); again.Value == nil || *again.Value != 0.5 {
		t.Fatalf("after marking the new finding: %+v; want 0.5", again)
	}
}

func TestMarkingSupersedesAPrecisionScoreWhoseScopeIsNoLongerMarked(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, view := precisionFixture(t)
	markAll(t, f, view.Run.ID, store.FindingReal, store.FindingReal, store.FindingFalse, store.FindingReal)
	captureReview(t, f.db, view.Run.ID, "check", 2, "m2", "a different nit")

	// No sweep between: the next mark finds the scope no longer marked.
	first := precisionView(t, f, view.Run.ID, "precision").Findings[0]
	if _, err := f.scoring.MarkFinding(ctx, FindingMark{RunID: view.Run.ID, StepPath: first.StepPath, Effect: first.Effect,
		Index: first.Index, Digest: first.Digest, Mark: store.FindingReal}); err != nil {
		t.Fatal(err)
	}
	if waiting := precisionView(t, f, view.Run.ID, "precision"); waiting.Status != workflowengine.ScorePending || waiting.Value != nil {
		t.Fatalf("after a mark with a finding unmarked: %+v; want pending", waiting)
	}
}

func TestAChangedPrecisionThresholdScoresTheSameValueAgain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f, view := precisionFixture(t)
	markAll(t, f, view.Run.ID, store.FindingReal, store.FindingReal, store.FindingFalse, store.FindingReal)
	before := precisionView(t, f, view.Run.ID, "precision")
	if before.Pass == nil || !*before.Pass {
		t.Fatalf("before = %+v; want a pass at gte 0.5", before)
	}

	f.writeEval(t, strings.Replace(precisionEval, "threshold: { gte: 0.5 }", "threshold: { gte: 0.8 }", 1))
	f.scoring.Sweep(ctx)
	after := precisionView(t, f, view.Run.ID, "precision")
	if after.Value == nil || *after.Value != 0.75 || after.Pass == nil || *after.Pass || after.Stale || after.By != store.ScoredByHuman {
		t.Fatalf("after the threshold changed: %+v; want 0.75 failing at gte 0.8", after)
	}
}
