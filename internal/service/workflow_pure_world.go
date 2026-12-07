package service

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// A pure trial's agent works in its trial's world (LEG-927, spec LEG-905 §
// Pure evals): the clone or scratch repository its fixture made. In a pure
// trial run, an agent step that names no folder starts its agent there; one
// that names a folder outside the world, or a repository to clone, is
// refused; and a run whose world cannot be found starts no agent at all
// (spawn_refused, an infra code), so a trial's agent never works in the
// operator's own folders.

// spawnsAgentInWorld are the step types whose agent works in a folder:
// agent.run (a fresh agent, or a task's) and agent.dispatch.
var spawnsAgentInWorld = map[string]bool{"agent.run": true, "agent.dispatch": true}

// placeInTrialWorld gives a pure trial's agent step its world's folder
// (ResolvedWorkflowStep.TrialDir), or refuses the step. Any other step, or a
// step of a run that is no pure trial, is left as it is.
func (s *WorkflowService) placeInTrialWorld(ctx context.Context, run store.WorkflowRun, step *ResolvedWorkflowStep) error {
	if run.TrialMode != store.TrialPure || !spawnsAgentInWorld[step.Type] {
		return nil
	}
	trial, err := trialOfRun(ctx, s.store, run.ID)
	if err != nil || trial.WorldDir == "" {
		why := "it has no world"
		if err != nil {
			why = err.Error()
		}
		return &WorkflowStepError{Code: WorkflowStepSpawnRefused,
			Message: fmt.Sprintf("a pure trial's agent works only in its trial's world, and this run's cannot be found: %s", why)}
	}
	if repo, _ := workflowString(step.With, "repo", false); strings.TrimSpace(repo) != "" && step.Type == "agent.run" {
		return &WorkflowStepError{Code: WorkflowStepShadowRefused,
			Message: fmt.Sprintf("%s with repo is refused in a pure trial: its agent works in the trial's world (%s), never a clone of its own", step.Type, trial.WorldDir)}
	}
	if dir, _ := workflowString(step.With, "working_dir", false); strings.TrimSpace(dir) != "" && !insideFolder(trial.WorldDir, dir) {
		return &WorkflowStepError{Code: WorkflowStepShadowRefused,
			Message: fmt.Sprintf("%s with working_dir %q is refused in a pure trial: its agent works only in the trial's world (%s)", step.Type, dir, trial.WorldDir)}
	}
	step.TrialDir = trial.WorldDir
	return nil
}

// readsKnowledgeInWorld are the step types that read the knowledge base,
// which a pure trial reads in its own root.
var readsKnowledgeInWorld = map[string]bool{KnowledgeReadStepType: true, KnowledgeSearchStepType: true}

// bindTrialKnowledge binds a pure trial's knowledge steps to its trial's
// knowledge root (LEG-926), so they never read the operator's vault; a
// trial with no root refuses them. A shadow's read the real vault, as its
// shadow mode says, and so does every other run.
func (s *WorkflowService) bindTrialKnowledge(ctx context.Context, run store.WorkflowRun, step ResolvedWorkflowStep) (context.Context, error) {
	if run.TrialMode != store.TrialPure || !readsKnowledgeInWorld[step.Type] {
		return ctx, nil
	}
	refused := func(why string) error {
		return &WorkflowStepError{Code: WorkflowStepShadowRefused,
			Message: fmt.Sprintf("%s in a pure trial reads only the trial's own knowledge root, and %s", step.Type, why)}
	}
	trial, err := trialOfRun(ctx, s.store, run.ID)
	if err != nil {
		return ctx, refused("this run's trial cannot be found: " + err.Error())
	}
	roots, err := s.store.KnowledgeRootsOfTrial(ctx, trial.ID)
	if err != nil {
		return ctx, refused("its root cannot be read: " + err.Error())
	}
	if len(roots) == 0 {
		return ctx, refused("trial " + trial.ID + " has none")
	}
	return WithKnowledgeRoot(ctx, roots[0].Root), nil
}

// insideFolder says whether path is folder or inside it.
func insideFolder(folder, path string) bool {
	rel, err := filepath.Rel(filepath.Clean(folder), filepath.Clean(path))
	return err == nil && filepath.IsAbs(path) && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// trialOfRun is the trial whose run it is, or whose run called it (a
// workflow.run child); store.ErrNotFound for a run of no trial.
func trialOfRun(ctx context.Context, db *store.Store, runID string) (store.EvalTrial, error) {
	seen := map[string]bool{}
	for runID != "" && !seen[runID] {
		seen[runID] = true
		trial, err := db.EvalTrialOfRun(ctx, runID)
		if err == nil || !errors.Is(err, store.ErrNotFound) {
			return trial, err
		}
		view, err := db.GetWorkflowRun(ctx, runID)
		if err != nil {
			return store.EvalTrial{}, err
		}
		runID = view.Run.ParentRunID
	}
	return store.EvalTrial{}, store.ErrNotFound
}
