package service

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// addShadowView fills what a run page shows of trials (LEG-923): a shadow's
// primary, a primary's shadows, and each captured step beside the
// primary's same step. What cannot be read is left out: the run still
// shows, and a captured step still says it sent nothing.
func (s *WorkflowService) addShadowView(ctx context.Context, view *store.WorkflowRunView) {
	if trials, err := s.store.EvalTrialsOfPrimary(ctx, view.Run.ID); err == nil {
		for _, trial := range trials {
			view.Shadows = append(view.Shadows, trialLink(trial, view.Run.ID))
		}
	}
	if view.Run.TrialMode == "" {
		return
	}
	view.ShadowOf = s.shadowOf(ctx, view.Run, 0)
	effects, err := s.store.ListCapturedWorkflowStepEffects(ctx, view.Run.ID)
	if err != nil || len(effects) == 0 {
		return
	}
	var primary *store.WorkflowRunView
	if view.ShadowOf != nil && view.ShadowOf.PrimaryRunID != "" {
		primary, _ = s.store.GetWorkflowRun(ctx, view.ShadowOf.PrimaryRunID)
	}
	byPath := map[string]store.WorkflowStepEffect{}
	for _, effect := range effects {
		byPath[effect.Path] = effect
	}
	for i := range view.Steps {
		effect, ok := byPath[view.Steps[i].Path]
		if !ok {
			continue
		}
		captured := &store.CapturedStepEffect{Effect: effect.Effect, Provider: effect.Provider,
			CapturedAt: effect.StartedAt.UTC().Format(time.RFC3339)}
		if json.Valid([]byte(effect.Payload)) {
			captured.Payload = json.RawMessage(effect.Payload)
		}
		if primary != nil {
			for _, step := range primary.Steps {
				if step.Path == view.Steps[i].Path {
					captured.Primary = &store.PrimaryStepEffect{RunID: primary.Run.ID, Status: step.Status,
						ResolvedInputsJSON: step.ResolvedInputsJSON, OutputsJSON: step.OutputsJSON}
					break
				}
			}
		}
		view.Steps[i].Captured = captured
	}
}

// maxShadowDepth bounds the walk up a trial's child runs.
const maxShadowDepth = 16

// shadowOf is the run a trial run shadows: its trial's primary, or, for a
// child run of a shadow, the primary's child at the same step. Nil for a
// run no trial row names (a pure trial's), or one whose primary cannot be
// read.
func (s *WorkflowService) shadowOf(ctx context.Context, run store.WorkflowRun, depth int) *store.RunTrialLink {
	trial, err := s.store.EvalTrialOfRun(ctx, run.ID)
	if err == nil {
		if trial.Mode != store.TrialShadow {
			return nil
		}
		link := trialLink(trial, trial.PrimaryRunID)
		return &link
	}
	if !errors.Is(err, store.ErrNotFound) || run.ParentRunID == "" || depth >= maxShadowDepth {
		return nil
	}
	parent, err := s.store.GetWorkflowRun(ctx, run.ParentRunID)
	if err != nil {
		return nil
	}
	up := s.shadowOf(ctx, parent.Run, depth+1)
	if up == nil {
		return nil
	}
	primaryParent, err := s.store.GetWorkflowRun(ctx, up.PrimaryRunID)
	if err != nil {
		return nil
	}
	link := *up
	link.RunID, link.PrimaryRunID = run.ID, ""
	for _, step := range primaryParent.Steps {
		if step.Path == run.ParentStepPath {
			link.PrimaryRunID = step.ChildRunID
		}
	}
	return &link
}

// trialLink is a trial as a run page links it.
func trialLink(trial store.EvalTrial, primaryRunID string) store.RunTrialLink {
	link := store.RunTrialLink{TrialID: trial.ID, Eval: trial.EvalName, Variant: trial.VariantName, Status: trial.Status,
		Reason: trial.Reason, PrimaryRunID: primaryRunID}
	if trial.RunID != nil {
		link.RunID = *trial.RunID
	}
	return link
}
