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

// EvalStageStopped is a gate's reason when the stage before it was
// cancelled: no variant goes on.
const EvalStageStopped = "the stage before was cancelled"

// AdvanceStages decides each staged start's gate whose stage before it has
// ended, and makes the cells of the variants that pass. It returns how many
// cells it made.
func (p *EvalPure) AdvanceStages(ctx context.Context) int {
	starts, err := p.db.StagedPureEvalStarts(ctx)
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
	var e workflowengine.Eval
	if err := json.Unmarshal([]byte(cells[0].EvalJSON), &e); err != nil {
		return 0, fmt.Errorf("the eval's snapshot: %w", err)
	}
	_, at := e.StageNamed(stageName)
	if at < 0 || at+1 >= len(e.Stages) {
		return 0, nil // the last stage: nothing after it
	}
	next := e.Stages[at+1]
	if decided, err := p.db.EvalStageGateDecided(ctx, evalName, dueAt, next.Name); err != nil || decided {
		return 0, err
	}
	ended, cancelled, lastEnd := stageEnded(cells)
	if !ended {
		return 0, nil
	}
	variants := variantNames(&e)
	baseline := e.BaselineVariant()
	var verdicts []workflowengine.GateVerdict
	if cancelled {
		for _, v := range variants {
			verdicts = append(verdicts, workflowengine.GateVerdict{Variant: v, Reason: EvalStageStopped})
		}
	} else {
		means, waiting, err := p.stageMeans(ctx, &e, next.Gate, cells)
		if err != nil {
			return 0, err
		}
		if waiting && p.opts.Now().Before(time.UnixMilli(lastEnd).Add(EvalStageScoreWait)) {
			return 0, nil
		}
		verdicts = workflowengine.DecideGate(next.Gate, variants, baseline, means)
	}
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
	var nextCells []store.EvalTrial
	if len(passed) > 0 {
		cellsOf := pureCellsOf{eval: &e, name: evalName, digest: cells[0].EvalDigest, snapshot: cells[0].EvalJSON,
			definition: cells[0].DefinitionJSON, dueAt: dueAt, overBudget: cells[0].OverBudget, made: p.opts.Now().UnixMilli()}
		if nextCells, err = cellsOf.stage(next, passed); err != nil {
			return 0, err
		}
	}
	written, err := p.db.DecideEvalStageGate(ctx, store.EvalStageGate{EvalName: evalName, DueAt: dueAt, Stage: next.Name, AfterStage: stageName,
		DecisionsJSON: string(decisions), DecidedMs: p.opts.Now().UnixMilli()}, nextCells)
	if errors.Is(err, store.ErrEvalStageGateExists) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	log.Printf("evals: %s (due %s): stage %s goes on with %v after %s", evalName, dueAt, next.Name, passed, stageName)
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
	sums := map[string]map[string]*sum{}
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
				if sums[c.VariantName] == nil {
					sums[c.VariantName] = map[string]*sum{}
				}
				if sums[c.VariantName][name] == nil {
					sums[c.VariantName][name] = &sum{}
				}
				sums[c.VariantName][name].total += value
				sums[c.VariantName][name].n++
			}
		}
	}
	out := map[string]map[string]workflowengine.GateScore{}
	for variant, byScorer := range sums {
		out[variant] = map[string]workflowengine.GateScore{}
		for name, s := range byScorer {
			mean := s.total / float64(s.n)
			out[variant][name] = workflowengine.GateScore{Mean: &mean, N: s.n}
		}
	}
	return out, waiting, nil
}

// runScoreValue is a run's score of a scorer at run (no step path), the
// newest live row: its value (a pass as 1 or 0) and its status; "" when
// there is no row yet.
func runScoreValue(scores []store.EvalScore, scorer string) (float64, string) {
	var newest *store.EvalScore
	for i := range scores {
		s := &scores[i]
		if s.ScorerName != scorer || s.StepPath != "" {
			continue
		}
		if newest == nil || s.UpdatedMs > newest.UpdatedMs || s.UpdatedMs == newest.UpdatedMs && s.ID > newest.ID {
			newest = s
		}
	}
	if newest == nil {
		return 0, ""
	}
	if newest.Status != workflowengine.ScoreScored {
		return 0, newest.Status
	}
	switch {
	case newest.Pass != nil && newest.Type == workflowengine.ScorePass:
		if *newest.Pass {
			return 1, newest.Status
		}
		return 0, newest.Status
	case newest.Value != nil:
		return *newest.Value, newest.Status
	}
	return 0, workflowengine.ScoreUnknown
}
