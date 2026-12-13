package workflow_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/workflow"
)

// A precision scorer (LEG-1090): a human scorer whose score is the share of
// the run's captured review findings the operator marked real.

const precisionScorer = "  - { name: precision, kind: human, at: run, type: ratio, findings: review, threshold: { gte: 0.5 } }\n"

func TestAHumanRatioScorerOverReviewFindingsLoads(t *testing.T) {
	t.Parallel()
	home := newEvalHome(t)
	writeEvalFile(t, filepath.Join(home.evals, "prod-errors.eval.yaml"), strings.Replace(liveEval, "budget:", precisionScorer+"budget:", 1))
	loaded := only(t, home.load(t))
	if !loaded.Valid {
		t.Fatalf("eval is not valid: %v", errorsOf(loaded))
	}
	scorer := loaded.Eval.Scorer("precision")
	if scorer == nil || scorer.Findings != workflow.ScorerFindingsReview || !scorer.MarksFindings() {
		t.Fatalf("scorer = %+v", scorer)
	}
	if operator := loaded.Eval.Scorer("operator"); operator.MarksFindings() {
		t.Fatal("a label scorer marks findings")
	}
}

func TestFindingsAreOnlyAHumanRatioScorersOverReviews(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, scorer, path, words string }{
		{"ratio without findings", "{ name: precision, kind: human, at: run, type: ratio }", "scorers[4].type", "a human scorer's type is label or pass"},
		{"findings on a label", "{ name: precision, kind: human, at: run, type: label, labels: [a, b], findings: review }", "scorers[4].findings", "findings are a ratio scorer's"},
		{"unknown findings", "{ name: precision, kind: human, at: run, type: ratio, findings: comments }", "scorers[4].findings", `findings is review, not "comments"`},
		{"findings on a check", "{ name: precision, kind: check, at: run, type: pass, findings: review, check: { field: outputs.posted, equals: true } }", "scorers[4].findings", "findings is not a check scorer's"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			home := newEvalHome(t)
			writeEvalFile(t, filepath.Join(home.evals, "prod-errors.eval.yaml"), strings.Replace(liveEval, "budget:", "  - "+c.scorer+"\nbudget:", 1))
			requireProblem(t, only(t, home.load(t)), c.path, c.words)
		})
	}
}

func TestAddingFindingsKeepsOtherScorersDigests(t *testing.T) {
	t.Parallel()
	home := newEvalHome(t)
	path := filepath.Join(home.evals, "prod-errors.eval.yaml")
	writeEvalFile(t, path, liveEval)
	before := only(t, home.load(t))
	writeEvalFile(t, path, strings.Replace(liveEval, "budget:", precisionScorer+"budget:", 1))
	after := only(t, home.load(t))
	for name, digest := range before.ScorerDigests {
		if after.ScorerDigests[name] != digest {
			t.Fatalf("scorer %s digest changed", name)
		}
	}
}
