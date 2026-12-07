package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// The scorecard (LEG-914, spec LEG-905 § Results surfaces): an eval's
// scores as observed variant × scorer, at each scorer's current digest,
// with unknown and error counted apart, never as fails.

const fastVariant = `{"agents":["tool-a"],"tiers":["fast"],"models":["model-1"],"executions":1}`
const slowVariant = `{"agents":["tool-b"],"tiers":["deep"],"models":["model-2"],"accounts":["work"],"executions":1}`

type scorecardFixture struct {
	*scoringFixture
	cards *EvalScorecards
}

func newScorecardFixture(t *testing.T) *scorecardFixture {
	t.Helper()
	f := newScoringFixture(t)
	return &scorecardFixture{scoringFixture: f, cards: NewEvalScorecards(f.db, EvalScorecardOptions{Evals: f.scoring.opts.Evals})}
}

// digest is a scorer's current digest in the loaded eval.
func (f *scorecardFixture) digest(t *testing.T, scorer string) string {
	t.Helper()
	for _, loaded := range f.scoring.opts.Evals(context.Background()) {
		if loaded.Name == "health" && loaded.ScorerDigests[scorer] != "" {
			return loaded.ScorerDigests[scorer]
		}
	}
	t.Fatalf("no digest for %s", scorer)
	return ""
}

// score writes a run-level score of the issues scorer.
func (f *scorecardFixture) score(t *testing.T, runID, digest, variant, status string, pass *bool, value *float64) {
	t.Helper()
	view, err := f.db.GetWorkflowRun(context.Background(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.PutEvalScore(context.Background(), store.EvalScore{RunID: runID, ScorerName: "issues", ScorerDigest: digest, ScorerKind: "check",
		EvalName: "health", SubjectDigest: view.Run.DefinitionDigest, Status: status, Type: "amount", Unit: "count", Value: value, Pass: pass,
		ObservedVariantJSON: variant}); err != nil {
		t.Fatal(err)
	}
}

func cellOf(t *testing.T, row ScorecardRow, scorer string) ScorecardCell {
	t.Helper()
	for _, cell := range row.Cells {
		if cell.Scorer == scorer {
			return cell
		}
	}
	t.Fatalf("row %s has no %s cell: %+v", row.Variant.Label, scorer, row.Cells)
	return ScorecardCell{}
}

func rowOf(t *testing.T, card *EvalScorecard, label string) ScorecardRow {
	t.Helper()
	for _, row := range card.Rows {
		if row.Variant.Label == label {
			return row
		}
	}
	t.Fatalf("no row %q in %+v", label, card.Rows)
	return ScorecardRow{}
}

func TestTheScorecardGroupsByObservedVariantWithUnknownAndErrorApart(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newScorecardFixture(t)
	issues := f.digest(t, "issues")
	for _, pass := range []bool{true, true, false} {
		f.score(t, f.run(t, "").Run.ID, issues, fastVariant, "scored", ptr(pass), ptr(2.0))
	}
	f.score(t, f.run(t, "").Run.ID, issues, slowVariant, "unknown", nil, nil)
	f.score(t, f.run(t, "").Run.ID, issues, slowVariant, "error", nil, nil)

	card, err := f.cards.Scorecard(ctx, "health", EvalScorecardFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if card.DefinitionMissing || card.Workflow != "health" {
		t.Fatalf("card = %+v", card)
	}
	fast := rowOf(t, card, "tool-a · fast · model-1")
	cell := cellOf(t, fast, "issues")
	if fast.Runs != 3 || cell.N != 3 || cell.Passed != 2 || cell.Failed != 1 || cell.PassRate == nil || *cell.PassRate < 0.66 || *cell.PassRate > 0.67 || cell.Thin {
		t.Fatalf("fast issues = %+v (runs %d)", cell, fast.Runs)
	}
	if cell.Mean == nil || *cell.Mean != 2 {
		t.Fatalf("an amount's mean = %v", cell.Mean)
	}
	// Unknown and error are counted apart: never a fail, and no rate.
	slow := cellOf(t, rowOf(t, card, "tool-b · deep · model-2 · account work"), "issues")
	if slow.N != 0 || slow.Failed != 0 || slow.Unknown != 1 || slow.Errors != 1 || slow.PassRate != nil || !slow.Thin {
		t.Fatalf("slow issues = %+v", slow)
	}
	// Each scorer the eval has is a column, at its current digest.
	if len(card.Scorers) != 6 || card.Scorers[0].Name != "issues" || card.Scorers[0].Digest != issues {
		t.Fatalf("scorers = %+v", card.Scorers)
	}
	// Cost medians are read from the trace: wall time is known for each
	// run; tokens were never captured, so no median and never 0.
	if fast.Cost.WallS.N != 3 || fast.Cost.WallS.Value == nil {
		t.Fatalf("wall median = %+v", fast.Cost.WallS)
	}
	if fast.Cost.Tokens.Value != nil || fast.Cost.Tokens.N != 0 {
		t.Fatalf("tokens median = %+v; want unknown", fast.Cost.Tokens)
	}
	if total := cellOf(t, card.Totals, "issues"); total.N != 3 || total.Unknown != 1 || total.Errors != 1 {
		t.Fatalf("totals = %+v", total)
	}
}

func TestTheScorecardShowsTheCurrentDigestAfterAScorerEdit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newScorecardFixture(t)
	old := f.digest(t, "issues")
	run := f.run(t, "").Run.ID
	f.score(t, run, old, fastVariant, "scored", ptr(false), ptr(0.0))

	f.writeEval(t, strings.Replace(scoredEval, "at_least: 1 }", "at_least: 2 }", 1))
	current := f.digest(t, "issues")
	if current == old {
		t.Fatal("the edit kept the digest")
	}
	f.score(t, run, current, fastVariant, "scored", ptr(true), ptr(2.0))

	card, err := f.cards.Scorecard(ctx, "health", EvalScorecardFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if card.Scorers[0].Digest != current {
		t.Fatalf("scorer digest = %s, want the current %s", card.Scorers[0].Digest, current)
	}
	if cell := cellOf(t, rowOf(t, card, "tool-a · fast · model-1"), "issues"); cell.N != 1 || cell.Passed != 1 {
		t.Fatalf("issues = %+v; want only the current digest's score", cell)
	}
}

func TestADeletedEvalKeepsItsScorecardMarkedDefinitionMissing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newScorecardFixture(t)
	issues := f.digest(t, "issues")
	f.score(t, f.run(t, "").Run.ID, issues, fastVariant, "scored", ptr(true), ptr(1.0))
	if err := os.Remove(filepath.Join(f.evals, "health.eval.yaml")); err != nil {
		t.Fatal(err)
	}

	card, err := f.cards.Scorecard(ctx, "health", EvalScorecardFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if !card.DefinitionMissing || len(card.Scorers) != 1 || card.Scorers[0].Digest != issues {
		t.Fatalf("card = %+v", card)
	}
	if cell := cellOf(t, rowOf(t, card, "tool-a · fast · model-1"), "issues"); cell.Passed != 1 {
		t.Fatalf("issues = %+v", cell)
	}
	if _, err := f.cards.Scorecard(ctx, "never", EvalScorecardFilter{}); !errors.Is(err, ErrEvalNotFound) {
		t.Fatalf("an eval with no file and no scores: %v", err)
	}
}

func TestTheScorecardHasATableBySubjectVersionAndShowsTheNewestByDefault(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newScorecardFixture(t)
	issues := f.digest(t, "issues")
	older := f.run(t, "").Run.ID
	f.score(t, older, issues, fastVariant, "scored", ptr(false), ptr(0.0))
	endedAt(t, f.db, older, time.Now().Add(-48*time.Hour))
	if _, err := f.db.DB().Exec(`UPDATE workflow_runs SET definition_digest = 'sha256:old' WHERE id = ?`, older); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.DB().Exec(`UPDATE eval_scores SET subject_digest = 'sha256:old' WHERE run_id = ?`, older); err != nil {
		t.Fatal(err)
	}
	newer := f.run(t, "")
	f.score(t, newer.Run.ID, issues, fastVariant, "scored", ptr(true), ptr(2.0))

	card, err := f.cards.Scorecard(ctx, "health", EvalScorecardFilter{SubjectDigest: EvalSubjectNewest})
	if err != nil {
		t.Fatal(err)
	}
	if card.SubjectDigest != newer.Run.DefinitionDigest {
		t.Fatalf("subject shown = %s, want the newest %s", card.SubjectDigest, newer.Run.DefinitionDigest)
	}
	if cell := cellOf(t, card.Totals, "issues"); cell.N != 1 || cell.Passed != 1 {
		t.Fatalf("newest version's issues = %+v", cell)
	}
	if len(card.Versions) != 2 || card.Versions[0].SubjectDigest != newer.Run.DefinitionDigest || card.Versions[1].SubjectDigest != "sha256:old" {
		t.Fatalf("versions = %+v", card.Versions)
	}
	if cell := cellOf(t, ScorecardRow{Cells: card.Versions[1].Cells}, "issues"); cell.Failed != 1 {
		t.Fatalf("old version's issues = %+v", cell)
	}

	// A since after the older run leaves only the newer.
	since := time.Now().Add(-time.Hour)
	all, err := f.cards.Scorecard(ctx, "health", EvalScorecardFilter{Since: &since})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Versions) != 1 || all.SubjectDigest != "" {
		t.Fatalf("since: versions = %+v, subject %q", all.Versions, all.SubjectDigest)
	}
}

func TestAMixedTrialOrOneThatRanAnotherVariantIsShownAndNotCounted(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newScorecardFixture(t)
	issues := f.digest(t, "issues")
	counted := f.run(t, "").Run.ID
	f.score(t, counted, issues, fastVariant, "scored", ptr(true), ptr(2.0))

	// Assigned tool-b at deep, observed running tool-a at fast.
	moved := f.run(t, "").Run.ID
	if _, err := f.db.DB().Exec(`UPDATE workflow_runs SET variant_json = ? WHERE id = ?`,
		`{"eval":"health","variant":{"name":"deep-b","agent":"tool-b","tier":"deep"},"steps":["check"]}`, moved); err != nil {
		t.Fatal(err)
	}
	f.score(t, moved, issues, fastVariant, "scored", ptr(false), ptr(0.0))

	mixed := f.run(t, "").Run.ID
	if err := f.db.InsertEvalTrial(ctx, store.EvalTrial{ID: "trial-mixed", EvalName: "health", Mode: store.EvalTrialRotate, VariantName: "baseline",
		Status: store.EvalTrialPending}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.SetEvalTrialRun(ctx, "trial-mixed", mixed); err != nil {
		t.Fatal(err)
	}
	if err := f.db.SetEvalTrialStatus(ctx, "trial-mixed", store.EvalTrialMixed, ""); err != nil {
		t.Fatal(err)
	}
	f.score(t, mixed, issues, fastVariant, "scored", ptr(false), ptr(0.0))

	card, err := f.cards.Scorecard(ctx, "health", EvalScorecardFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if cell := cellOf(t, rowOf(t, card, "tool-a · fast · model-1"), "issues"); cell.N != 1 || cell.Passed != 1 {
		t.Fatalf("counted issues = %+v", cell)
	}
	reasons := map[string]ScorecardRunNote{}
	for _, note := range card.NotCounted {
		reasons[note.RunID] = note
	}
	if note := reasons[moved]; note.Assigned != "deep-b" || note.Observed != "tool-a · fast · model-1" || !strings.Contains(note.Reason, "observed") {
		t.Fatalf("moved = %+v", note)
	}
	if note := reasons[mixed]; !strings.Contains(note.Reason, "mixed") {
		t.Fatalf("mixed = %+v", note)
	}
	// A rotate trial's run is in mode rotate; the plain run is live.
	if modes := card.Options.Modes; len(modes) != 2 {
		t.Fatalf("modes = %v", modes)
	}
	live, err := f.cards.Scorecard(ctx, "health", EvalScorecardFilter{Mode: "live"})
	if err != nil {
		t.Fatal(err)
	}
	if len(live.NotCounted) != 1 {
		t.Fatalf("live only: not counted = %+v", live.NotCounted)
	}
}

func TestTheOperatorsHumanScoreStaysOnTheScorecardAfterTheHumanScorerIsEdited(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newScorecardFixture(t)
	f.scoring.Sweep(ctx)
	// A trial is always scored, so a new digest would wait on it again.
	trial := f.run(t, store.TrialShadow).Run.ID
	f.scoring.Sweep(ctx)
	if _, err := f.scoring.SetHumanScore(ctx, HumanScore{RunID: trial, Eval: "health", Scorer: "operator", Label: "good"}); err != nil {
		t.Fatal(err)
	}
	old := f.digest(t, "operator")
	f.writeEval(t, strings.Replace(scoredEval, "labels: [good, bad]", "labels: [good, bad, mixed]", 1))
	if f.digest(t, "operator") == old {
		t.Fatal("the edit kept the digest")
	}
	f.scoring.Sweep(ctx)

	// No row waits for the operator where they have scored.
	scores, err := f.db.ListEvalScores(ctx, store.EvalScoreFilter{RunID: trial, ScorerName: "operator"})
	if err != nil {
		t.Fatal(err)
	}
	if len(scores) != 1 || scores[0].By != store.ScoredByHuman {
		t.Fatalf("operator rows = %+v; want only the operator's", scores)
	}
	card, err := f.cards.Scorecard(ctx, "health", EvalScorecardFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if cell := cellOf(t, card.Totals, "operator"); cell.N != 1 || cell.Passed != 1 || cell.Pending != 0 {
		t.Fatalf("operator = %+v; want the operator's score counted", cell)
	}
}
