package service

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"sort"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// Rotate (LEG-925, spec LEG-905 § Variants and rotate). A top-level real
// run of a workflow a loaded rotate eval covers, started by hand or by a
// trigger, takes one of the eval's variants, the baseline included: the
// variant with the fewest rotate trials (ties in list order), picked and
// written with the run's binding in one store transaction before the
// run's first step. Its effects are real: the run is not an eval run.
//
// Before the pick, each variant's tool passes the availability preflight
// (EvalAvailability); a variant that fails it is skipped for that run with
// its reason, and the run takes the next. Rotate adds no runs, so of the
// budget only the meters apply: while the picked variant's meter is over
// meter_ceiling, or a usage rule on it is latched, the run takes the
// baseline and the trial records why. A run already bound to a variant,
// an eval's own run, a trial and a child run are never rotated.

// EvalRotateOptions are what rotate reads, each on every call.
type EvalRotateOptions struct {
	// Evals are the loaded evals (EvalService.List).
	Evals func(ctx context.Context) []workflowengine.LoadedEval
	// Available is the availability preflight of a variant
	// (EvalAvailability.Variant): "" when it can run, else the reason to
	// skip it. Nil takes every variant as available.
	Available func(ctx context.Context, v workflowengine.Variant) (string, error)
	// Hold says why a variant's trial must take the baseline: the meters
	// (EvalBudgets.RotateCheck); "" for none. Nil holds nothing.
	Hold EvalTrialCheck
}

// EvalRotate picks a rotate eval's variant for each real run of its
// workflow (WorkflowRunCreatedListener).
type EvalRotate struct {
	db   *store.Store
	opts EvalRotateOptions
}

// NewEvalRotate makes the rotate picker.
func NewEvalRotate(db *store.Store, opts EvalRotateOptions) *EvalRotate {
	return &EvalRotate{db: db, opts: opts}
}

// RunCreated picks the variant of a run just recorded, before its first
// step. It never fails the run: what it cannot do it logs, and the run
// goes on unrotated.
func (r *EvalRotate) RunCreated(ctx context.Context, created WorkflowRunCreated) {
	if r.opts.Evals == nil {
		return
	}
	run := created.Run
	if run.ParentRunID != "" || run.TrialMode != "" || run.VariantJSON != "" {
		return
	}
	if eval, err := IsEvalRun(ctx, r.db, run.ID); err != nil || eval {
		return
	}
	for _, loaded := range r.opts.Evals(ctx) {
		e := loaded.Eval
		if !loaded.Valid || e == nil || e.Kind != workflowengine.EvalLive || e.Mode != workflowengine.EvalModeRotate || e.Subject.Workflow != run.WorkflowName {
			continue
		}
		// Load allows one rotate eval per workflow: the first is it.
		if err := r.rotate(ctx, loaded, run, created.RawInputs); err != nil && !errors.Is(err, store.ErrEvalTrialExists) {
			log.Printf("evals: rotating run %s for %s: %v", run.ID, loaded.Name, err)
		}
		return
	}
}

// rotateVariant is one variant as the pick sees it: its place in the list,
// why it cannot run ("" when it can), why it must take the baseline.
type rotateVariant struct {
	variant     workflowengine.Variant
	index       int
	unavailable string
	held        string
	binding     string
}

func (r *EvalRotate) rotate(ctx context.Context, loaded workflowengine.LoadedEval, run store.WorkflowRun, rawInputs map[string]string) error {
	if len(loaded.Eval.Variants) == 0 {
		return nil
	}
	snapshot, err := json.Marshal(loaded.Eval)
	if err != nil {
		return err
	}
	if rawInputs == nil {
		rawInputs = map[string]string{}
	}
	inputs, err := json.Marshal(rawInputs)
	if err != nil {
		return err
	}
	// The preflight and the meters run commands and read the quota: they
	// are asked of every variant before the transaction, which then only
	// counts, picks and writes.
	var variants []rotateVariant
	baseline := -1
	for i, v := range loaded.Eval.Variants {
		binding, err := json.Marshal(RunVariantFor(loaded.Eval, v))
		if err != nil {
			return err
		}
		rv := rotateVariant{variant: v, index: i, binding: string(binding)}
		if v.IsBaseline() {
			if baseline < 0 {
				baseline = len(variants)
			}
			variants = append(variants, rv)
			continue
		}
		if r.opts.Available != nil {
			reason, err := r.opts.Available(ctx, v)
			if err != nil {
				reason = EvalSkipCheckFailed + ": " + v.Name + ": " + err.Error()
			}
			rv.unavailable = reason
		}
		if rv.unavailable == "" && r.opts.Hold != nil {
			candidate := EvalTrialCandidate{Eval: loaded, Primary: run, Trial: store.EvalTrial{EvalName: loaded.Name, Mode: store.EvalTrialRotate, VariantName: v.Name, VariantJSON: rv.binding}}
			reason, err := r.opts.Hold(ctx, candidate)
			if err != nil {
				// A quota that cannot be read holds the variant: rotate never
				// risks the operator's rules.
				reason = EvalSkipCheckFailed + ": " + err.Error()
			}
			rv.held = reason
		}
		variants = append(variants, rv)
	}
	row := func(rv rotateVariant) store.EvalTrial {
		return store.EvalTrial{ID: workflowID("et-"), EvalName: loaded.Name, EvalJSON: string(snapshot), EvalDigest: loaded.Digest,
			VariantName: rv.variant.Name, VariantJSON: rv.binding, InputsJSON: string(inputs)}
	}
	runID := run.ID
	_, err = r.db.PickRotateEvalTrial(ctx, loaded.Name, run.ID, func(counts map[string]int) (store.RotateEvalChoice, error) {
		order := append([]rotateVariant(nil), variants...)
		sort.SliceStable(order, func(i, j int) bool { return counts[order[i].variant.Name] < counts[order[j].variant.Name] })
		var choice store.RotateEvalChoice
		for _, rv := range order {
			if rv.unavailable != "" {
				// Skipped for this run, so the operator sees why the
				// variant has no trials; the run takes the next.
				skipped := row(rv)
				skipped.PrimaryRunID, skipped.Status, skipped.Reason = runID, store.EvalTrialSkipped, rv.unavailable
				choice.Skipped = append(choice.Skipped, skipped)
				continue
			}
			trial := row(rv)
			trial.RunID, trial.Status = &runID, store.EvalTrialApplied
			if rv.held != "" {
				if baseline < 0 {
					// No baseline to fall back on (load refuses such an
					// eval): the run is not rotated.
					trial.RunID, trial.Status, trial.Reason = nil, store.EvalTrialSkipped, rv.held
					trial.PrimaryRunID = runID
					choice.Trial = trial
					return choice, nil
				}
				trial = row(variants[baseline])
				trial.RunID, trial.Status, trial.Reason = &runID, store.EvalTrialApplied, rv.held+" (variant "+rv.variant.Name+")"
				choice.Trial, choice.VariantJSON = trial, variants[baseline].binding
				return choice, nil
			}
			choice.Trial, choice.VariantJSON = trial, rv.binding
			return choice, nil
		}
		// Every variant was skipped (no baseline): the run runs unrotated.
		if n := len(choice.Skipped); n > 0 {
			choice.Trial, choice.Skipped = choice.Skipped[n-1], choice.Skipped[:n-1]
		}
		return choice, nil
	})
	return err
}
