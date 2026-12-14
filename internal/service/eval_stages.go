package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// Staged pure evals. `legato eval run` makes only the first stage's cells
// (EvalPure.run). AdvanceStages, on the starter's tick in the process that
// serves the broker, goes over each start's stages: once every cell of a
// stage has ended (none pending, none whose run still runs) and its gate
// scorers have scored them (or EvalStageScoreWait has passed since the
// last ended), it applies the next stage's gate to the stage's scores,
// records what it decided (eval_stage_gates, once per eval, due time and
// stage, whichever process gets there first) and makes the next stage's
// cells for the variants that went on, the baseline always among them. A
// stage any of whose cells the operator cancelled stops the run there.

// EvalStageScoreWait is how long a stage's gate waits for its scores after
// the stage's last cell ended; a score still pending then counts as none.
const EvalStageScoreWait = time.Hour

// EvalStageQuiet is how long a staged start's stage may go unchanged and
// still be advanced: longer than a held cell waits (EvalBudgetExpiry) and
// a gate waits for its scores (EvalStageScoreWait), so a stage quiet for
// longer has nothing left to decide.
const EvalStageQuiet = EvalBudgetExpiry + 2*EvalStageScoreWait

// EvalStageStopped is a gate's reason when the stage before it was
// cancelled: no variant goes on.
const EvalStageStopped = "the stage before was cancelled"

// AdvanceStages decides each staged start's gate whose stage before it has
// ended, and makes the cells of the variants that pass. It returns how many
// cells it made.
func (p *EvalPure) AdvanceStages(ctx context.Context) int {
	starts, err := p.db.StagedPureEvalStarts(ctx, p.opts.Now().Add(-EvalStageQuiet))
	if err != nil {
		log.Printf("evals: the staged runs: %v", err)
		return 0
	}
	made := 0
	for _, start := range starts {
		n, err := p.advance(ctx, start.EvalName, start.DueAt, start.Stage)
		if err != nil {
			log.Printf("evals: %s (due %s), after stage %s: %v", start.EvalName, start.DueAt, start.Stage, err)
		}
		made += n
	}
	if made > 0 && p.opts.Queued != nil {
		p.opts.Queued()
	}
	return made
}

// advance decides the gate after one stage of one start, when it is due.
func (p *EvalPure) advance(ctx context.Context, evalName, dueAt, stageName string) (int, error) {
	cells, err := p.db.PureEvalStageCells(ctx, evalName, dueAt, stageName)
	if err != nil || len(cells) == 0 {
		return 0, err
	}
	e, next, due, err := p.nextStageDue(ctx, cells, stageName)
	if err != nil || !due {
		return 0, err
	}
	verdicts, ready, err := p.decideStage(ctx, e, next, cells)
	if err != nil || !ready {
		return 0, err
	}
	return p.recordStage(ctx, e, next, stageName, cells, verdicts)
}

// nextStageDue is the cells' eval and the stage after theirs, and whether
// its gate is still to decide: false after the last stage, or once
// decided.
func (p *EvalPure) nextStageDue(ctx context.Context, cells []store.EvalTrial, stageName string) (*workflowengine.Eval, workflowengine.EvalStage, bool, error) {
	var e workflowengine.Eval
	if err := json.Unmarshal([]byte(cells[0].EvalJSON), &e); err != nil {
		return nil, workflowengine.EvalStage{}, false, fmt.Errorf("the eval's snapshot: %w", err)
	}
	_, at := e.StageNamed(stageName)
	if at < 0 || at+1 >= len(e.Stages) {
		return nil, workflowengine.EvalStage{}, false, nil // the last stage: nothing after it
	}
	next := e.Stages[at+1]
	decided, err := p.db.EvalStageGateDecided(ctx, cells[0].EvalName, cells[0].DueAt, next.Name)
	return &e, next, err == nil && !decided, err
}

// decideStage is the next stage's gate over a stage's cells, once they
// have all ended and their scores are in (or waited for long enough);
// ready is false until then. A cancelled stage drops every variant.
func (p *EvalPure) decideStage(ctx context.Context, e *workflowengine.Eval, next workflowengine.EvalStage, cells []store.EvalTrial) ([]workflowengine.GateVerdict, bool, error) {
	ended, cancelled, lastEnd := stageEnded(cells)
	switch {
	case !ended:
		return nil, false, nil
	case cancelled:
		return stoppedVerdicts(variantNames(e)), true, nil
	}
	means, waiting, err := p.stageMeans(ctx, e, next.Gate, cells)
	if err != nil {
		return nil, false, err
	}
	if waiting && p.opts.Now().Before(time.UnixMilli(lastEnd).Add(EvalStageScoreWait)) {
		return nil, false, nil
	}
	return workflowengine.DecideGate(next.Gate, variantNames(e), e.BaselineVariant(), means), true, nil
}

// allOverBudget says the run was over budget: every cell of the stage
// before was (`eval run --over-budget`). A cell released on its own does
// not make the next stage over budget.
func allOverBudget(cells []store.EvalTrial) bool {
	return !slices.ContainsFunc(cells, func(c store.EvalTrial) bool { return !c.OverBudget })
}

// stoppedVerdicts drop every variant: the stage before was cancelled.
func stoppedVerdicts(variants []string) []workflowengine.GateVerdict {
	out := make([]workflowengine.GateVerdict, 0, len(variants))
	for _, v := range variants {
		out = append(out, workflowengine.GateVerdict{Variant: v, Reason: EvalStageStopped})
	}
	return out
}

// recordStage writes the gate and the passing variants' cells of the next
// stage, once; it returns how many cells it made.
func (p *EvalPure) recordStage(ctx context.Context, e *workflowengine.Eval, next workflowengine.EvalStage, stageName string, cells []store.EvalTrial, verdicts []workflowengine.GateVerdict) (int, error) {
	var passed []string
	for _, v := range verdicts {
		if v.Passed {
			passed = append(passed, v.Variant)
		}
	}
	decisions, err := json.Marshal(verdicts)
	if err != nil {
		return 0, err
	}
	first := cells[0]
	var nextCells []store.EvalTrial
	if len(passed) > 0 {
		cellsOf := pureCellsOf{eval: e, name: first.EvalName, digest: first.EvalDigest, snapshot: first.EvalJSON,
			definition: first.DefinitionJSON, dueAt: first.DueAt, overBudget: allOverBudget(cells), made: p.opts.Now().UnixMilli()}
		if nextCells, err = cellsOf.stage(next, passed); err != nil {
			return 0, err
		}
	}
	written, err := p.db.DecideEvalStageGate(ctx, store.EvalStageGate{EvalName: first.EvalName, DueAt: first.DueAt, Stage: next.Name, AfterStage: stageName,
		DecisionsJSON: string(decisions), DecidedMs: p.opts.Now().UnixMilli()}, nextCells)
	if errors.Is(err, store.ErrEvalStageGateExists) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	log.Printf("evals: %s (due %s): stage %s goes on with %v after %s", first.EvalName, first.DueAt, next.Name, passed, stageName)
	return len(written), nil
}

// variantNames are the eval's variants by name, "" for one with none.
func variantNames(e *workflowengine.Eval) []string {
	if len(e.Variants) == 0 {
		return []string{""}
	}
	out := make([]string, 0, len(e.Variants))
	for _, v := range e.Variants {
		out = append(out, v.Name)
	}
	return out
}

// stageEnded says whether every cell of a stage has ended (none pending,
// none whose run still runs), whether the operator cancelled any, and
// when the last one changed.
func stageEnded(cells []store.EvalTrial) (ended, cancelled bool, last int64) {
	for _, c := range cells {
		last = max(last, c.UpdatedMs)
		if c.Reason == EvalTrialCancelled {
			cancelled = true
		}
		switch c.Status {
		case store.EvalTrialPending:
			return false, cancelled, last
		case store.EvalTrialApplied, store.EvalTrialMixed:
			if c.RunID == nil || !WorkflowRunTerminal(c.RunStatus) {
				return false, cancelled, last
			}
		}
	}
	return true, cancelled, last
}

// stageMeans are each variant's mean of each gate scorer over a stage's
// counted trials (applied, their runs' scores at run), and whether a score
// of one is still pending.
func (p *EvalPure) stageMeans(ctx context.Context, e *workflowengine.Eval, gate workflowengine.StageGate, cells []store.EvalTrial) (map[string]map[string]workflowengine.GateScore, bool, error) {
	var scorers []string
	for _, rule := range gate {
		if name := rule.ScorerName(); !slices.Contains(scorers, name) {
			scorers = append(scorers, name)
		}
	}
	type sum struct {
		total float64
		n     int
	}
	sums := map[[2]string]sum{}
	waiting := false
	for _, c := range cells {
		if c.Status != store.EvalTrialApplied || c.RunID == nil {
			continue // skipped, unscored or mixed: no score counts
		}
		scores, err := p.db.ListEvalScores(ctx, store.EvalScoreFilter{RunID: *c.RunID, EvalName: e.Name})
		if err != nil {
			return nil, false, err
		}
		for _, name := range scorers {
			value, state := runScoreValue(scores, name)
			switch state {
			case workflowengine.ScorePending, "":
				waiting = true
			case workflowengine.ScoreScored:
				key := [2]string{c.VariantName, name}
				sums[key] = sum{total: sums[key].total + value, n: sums[key].n + 1}
			}
		}
	}
	out := map[string]map[string]workflowengine.GateScore{}
	for key, s := range sums {
		if out[key[0]] == nil {
			out[key[0]] = map[string]workflowengine.GateScore{}
		}
		mean := s.total / float64(s.n)
		out[key[0]][key[1]] = workflowengine.GateScore{Mean: &mean, N: s.n}
	}
	return out, waiting, nil
}

// runScoreValue is a run's score of a scorer at run (no step path), the
// newest live row: its value (a pass as 1 or 0) and its status; "" when
// there is no row yet.
func runScoreValue(scores []store.EvalScore, scorer string) (float64, string) {
	newest := newestRunScore(scores, scorer)
	switch {
	case newest == nil:
		return 0, ""
	case newest.Status != workflowengine.ScoreScored:
		return 0, newest.Status
	case newest.Type == workflowengine.ScorePass && newest.Pass != nil:
		return passValue(*newest.Pass), newest.Status
	case newest.Value != nil:
		return *newest.Value, newest.Status
	}
	return 0, workflowengine.ScoreUnknown
}

// newestRunScore is a run's newest live score of a scorer at run (no step
// path), nil when there is none.
func newestRunScore(scores []store.EvalScore, scorer string) *store.EvalScore {
	var newest *store.EvalScore
	for i := range scores {
		s := &scores[i]
		if s.ScorerName == scorer && s.StepPath == "" && (newest == nil || newerScore(s, newest)) {
			newest = s
		}
	}
	return newest
}

func newerScore(a, b *store.EvalScore) bool {
	return a.UpdatedMs > b.UpdatedMs || a.UpdatedMs == b.UpdatedMs && a.ID > b.ID
}

// passValue is a pass as a gate's mean counts it.
func passValue(pass bool) float64 {
	if pass {
		return 1
	}
	return 0
}
