package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// Staged pure evals: a run makes only its first stage's cells; once they
// ended and scored, the next stage's gate decides which variants go on
// (the baseline always), and only theirs are made.

// stagedEval screens one case once on a small tier, then runs the variants
// whose ran mean is 1 on every case twice.
const stagedEval = `name: staged
kind: pure
subject:
  inputs:
    goal: {type: string, required: true}
  steps:
    - id: work
      title: Work
      type: agent.run
      with: {prompt: "${{ workflow.inputs.goal }}"}
  step: work
variants:
  - { name: baseline }
  - { name: thrifty, agent: codex }
  - { name: lavish, agent: claude-code }
cases:
  - { name: small, inputs: { goal: tidy the readme }, fixture: { files: fixtures/small } }
  - { name: large, inputs: { goal: split the module }, fixture: { files: fixtures/small } }
stages:
  - { name: screen, cases: [small], repeats: 1, variant: { tier: small } }
  - { name: deep, after: screen, gate: { scorer: ran, min_mean: 1 }, repeats: 2 }
scorers:
  - { name: ran, kind: check, at: run, type: pass, check: { field: inputs.goal, empty: false } }
`

// runStage starts and ends every pending cell of the eval, one at a time.
func (f *pureFixture) runStage(t *testing.T, eval string) []store.EvalTrial {
	t.Helper()
	ctx := context.Background()
	var ran []store.EvalTrial
	for range 20 {
		f.pure.StartPending(ctx)
		running := f.running(t)
		if len(running) == 0 {
			break
		}
		for _, trial := range running {
			if _, err := f.workflows.Cancel(ctx, *trial.RunID, "done"); err != nil {
				t.Fatal(err)
			}
			ran = append(ran, trial)
		}
	}
	return ran
}

// score writes a pass score of ran for a trial's run.
func (f *pureFixture) score(t *testing.T, trial store.EvalTrial, status string, pass bool) {
	t.Helper()
	p := pass
	digest := "d1"
	for _, loaded := range f.pure.opts.Evals(context.Background()) {
		if loaded.Name == trial.EvalName {
			digest = loaded.ScorerDigests["ran"]
		}
	}
	if _, err := f.db.PutEvalScore(context.Background(), store.EvalScore{RunID: *trial.RunID, ScorerName: "ran", ScorerDigest: digest, ScorerKind: "check",
		EvalName: trial.EvalName, Status: status, Type: workflowengine.ScorePass, Pass: &p}); err != nil {
		t.Fatal(err)
	}
}

func stageCells(cells []store.EvalTrial, stage string) []store.EvalTrial {
	var out []store.EvalTrial
	for _, c := range cells {
		if c.Stage == stage {
			out = append(out, c)
		}
	}
	return out
}

func TestAStagedEvalRunsItsNextStageOnlyForTheVariantsItsGatePasses(t *testing.T) {
	t.Parallel()
	f := newPureFixture(t)
	ctx := context.Background()
	writeAt(t, f.evals, "staged.eval.yaml", stagedEval)
	run, err := f.pure.Run(ctx, "staged", EvalPureRunRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(run.Cells) != 3 {
		t.Fatalf("the run made %d cells, want the screen's 3 (1 case × 3 variants × 1 repeat)", len(run.Cells))
	}
	for _, c := range run.Cells {
		var bound RunVariant
		if err := json.Unmarshal([]byte(c.VariantJSON), &bound); err != nil {
			t.Fatal(err)
		}
		if c.Stage != "screen" || c.CaseName != "small" || bound.Variant.Tier != "small" || bound.Variant.Name != c.VariantName {
			t.Fatalf("screen cell %+v bound %+v; want stage screen, case small, tier small", c, bound.Variant)
		}
	}
	ran := f.runStage(t, "staged")
	if len(ran) != 3 {
		t.Fatalf("%d screen trials ran, want 3", len(ran))
	}
	if n := f.pure.AdvanceStages(ctx); n != 0 {
		t.Fatalf("the gate went on with %d cells before any score", n)
	}
	for _, trial := range ran {
		f.score(t, trial, workflowengine.ScoreScored, trial.VariantName != "thrifty")
	}
	if n := f.pure.AdvanceStages(ctx); n != 8 {
		t.Fatalf("the deep stage has %d cells, want 8 (2 cases × baseline and lavish × 2 repeats)", n)
	}
	if n := f.pure.AdvanceStages(ctx); n != 0 {
		t.Fatalf("a second advance made %d cells", n)
	}
	deep := stageCells(f.cells(t, "staged"), "deep")
	var variants []string
	for _, c := range deep {
		if !slices.Contains(variants, c.VariantName) {
			variants = append(variants, c.VariantName)
		}
		if strings.Contains(c.VariantJSON, `"tier":"small"`) {
			t.Fatalf("a deep cell kept the screen's tier: %s", c.VariantJSON)
		}
	}
	if slices.ContainsFunc(deep, func(c store.EvalTrial) bool { return c.OverBudget }) {
		t.Fatal("a run started within its budget made over-budget deep cells")
	}
	slices.Sort(variants)
	if !slices.Equal(variants, []string{"baseline", "lavish"}) {
		t.Fatalf("deep runs %v, want baseline and lavish", variants)
	}
	card, err := NewEvalScorecards(f.db, EvalScorecardOptions{Evals: f.pure.opts.Evals}).Scorecard(ctx, "staged", EvalScorecardFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(card.Gates) != 1 || card.Gates[0].Stage != "deep" || !slices.Equal(card.Options.Stages, []string{"screen"}) {
		t.Fatalf("the scorecard's gates %+v, stages %v", card.Gates, card.Options.Stages)
	}
	for _, row := range card.Rows {
		if row.Variant.Stage != "screen" || !strings.HasPrefix(row.Variant.Label, "screen · ") {
			t.Fatalf("a row of the screen's runs is %+v", row.Variant)
		}
	}
	if deepOnly, err := NewEvalScorecards(f.db, EvalScorecardOptions{Evals: f.pure.opts.Evals}).Scorecard(ctx, "staged", EvalScorecardFilter{Stage: "deep"}); err != nil || len(deepOnly.Rows) != 0 {
		t.Fatalf("the deep stage's rows before it ran: %+v (%v)", deepOnly, err)
	}
	gates, err := f.db.EvalStageGates(ctx, "staged", 0)
	if err != nil || len(gates) != 1 || gates[0].Stage != "deep" || gates[0].AfterStage != "screen" {
		t.Fatalf("gates %+v (%v)", gates, err)
	}
	var verdicts []workflowengine.GateVerdict
	if err := json.Unmarshal([]byte(gates[0].DecisionsJSON), &verdicts); err != nil {
		t.Fatal(err)
	}
	dropped := verdicts[slices.IndexFunc(verdicts, func(v workflowengine.GateVerdict) bool { return v.Variant == "thrifty" })]
	if dropped.Passed || !strings.Contains(dropped.Reason, "ran mean 0 is under 1") {
		t.Fatalf("thrifty's verdict %+v; want dropped with why", dropped)
	}
}

func TestAStagesGateWaitsForItsScoresThenGoesOnWithoutThem(t *testing.T) {
	t.Parallel()
	f := newPureFixture(t)
	ctx := context.Background()
	writeAt(t, f.evals, "staged.eval.yaml", stagedEval)
	if _, err := f.pure.Run(ctx, "staged", EvalPureRunRequest{OverBudget: true}); err != nil {
		t.Fatal(err)
	}
	ran := f.runStage(t, "staged")
	for _, trial := range ran {
		if trial.VariantName == "baseline" {
			f.score(t, trial, workflowengine.ScoreScored, true)
		}
	}
	f.now = time.Now()
	if n := f.pure.AdvanceStages(ctx); n != 0 {
		t.Fatalf("went on with %d cells while scores were missing", n)
	}
	f.now = time.Now().Add(EvalStageScoreWait + time.Minute)
	if n := f.pure.AdvanceStages(ctx); n != 4 {
		t.Fatalf("after the wait the deep stage has %d cells, want the baseline's 4", n)
	}
	for _, c := range stageCells(f.cells(t, "staged"), "deep") {
		if !c.OverBudget {
			t.Fatalf("deep cell %s of a run started over budget is not over budget", cellKey(c))
		}
	}
}

// A start whose stage has been quiet past EvalStageQuiet is not read again:
// it has nothing left to decide.
func TestAQuietStagedStartIsNotReadAgain(t *testing.T) {
	t.Parallel()
	f := newPureFixture(t)
	ctx := context.Background()
	writeAt(t, f.evals, "staged.eval.yaml", stagedEval)
	if _, err := f.pure.Run(ctx, "staged", EvalPureRunRequest{}); err != nil {
		t.Fatal(err)
	}
	f.runStage(t, "staged")
	f.now = time.Now().Add(EvalStageQuiet + time.Hour)
	if n := f.pure.AdvanceStages(ctx); n != 0 {
		t.Fatalf("a quiet start made %d cells", n)
	}
	if starts, err := f.db.StagedPureEvalStarts(ctx, f.now.Add(-EvalStageQuiet)); err != nil || len(starts) != 0 {
		t.Fatalf("starts %+v (%v), want none", starts, err)
	}
}

func TestACancelledStageStopsTheRun(t *testing.T) {
	t.Parallel()
	f := newPureFixture(t)
	ctx := context.Background()
	writeAt(t, f.evals, "staged.eval.yaml", stagedEval)
	if _, err := f.pure.Run(ctx, "staged", EvalPureRunRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pure.Cancel(ctx, "staged", EvalCancelRequest{}); err != nil {
		t.Fatal(err)
	}
	if n := f.pure.AdvanceStages(ctx); n != 0 {
		t.Fatalf("a cancelled run went on with %d cells", n)
	}
	gates, err := f.db.EvalStageGates(ctx, "staged", 0)
	if err != nil || len(gates) != 1 || !strings.Contains(gates[0].DecisionsJSON, EvalStageStopped) {
		t.Fatalf("gates %+v (%v); want the deep stage stopped", gates, err)
	}
}

func TestAnEvalWithoutStagesMakesEveryCellAtOnce(t *testing.T) {
	t.Parallel()
	f := newPureFixture(t)
	f.writeEval(t, "plain", "nightly", "")
	run, err := f.pure.Run(context.Background(), "plain", EvalPureRunRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(run.Cells) != 8 || slices.ContainsFunc(run.Cells, func(c store.EvalTrial) bool { return c.Stage != "" }) {
		t.Fatalf("%d cells, stages %v", len(run.Cells), fmt.Sprint(run.Cells))
	}
}
