package service

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// FoldUsageStep is a step's path with its loops' pass numbers folded, the
// same for every pass of a loop: review/2/pass is review/*/pass.
func FoldUsageStep(path string) string {
	parts := strings.Split(path, "/")
	for i, part := range parts {
		if part != "" && strings.Trim(part, "0123456789") == "" {
			parts[i] = "*"
		}
	}
	return strings.Join(parts, "/")
}

// usageSpanFailed says why an attribution was not recorded: usage is never
// worth the work it counts.
func usageSpanFailed(executionID string, err error) {
	if err != nil {
		log.Printf("token usage: attributing %s: %v", executionID, err)
	}
}

// spawnUsage records what a new execution's requests are for. What the
// caller does not say the store knows; a resumed conversation that goes on
// with the same run or loop keeps the attribution it had there.
func (a *agentService) spawnUsage(ctx context.Context, taskID, slot, profile string, opt AgentSpawnOptions, execution store.Execution) {
	span := store.UsageSpan{}
	if opt.Usage != nil {
		span = *opt.Usage
	} else if opt.SessionPolicy == "resume" && execution.WorkflowRunID == "" {
		if last, err := a.store.ResumedUsageSpan(ctx, taskID, slot); err == nil {
			span = *last
		} else if !errors.Is(err, store.ErrNotFound) {
			usageSpanFailed(execution.ID, err)
		}
	}
	span.ExecutionID, span.StartedAt, span.Slot, span.Profile = execution.ID, execution.StartedAt, slot, profile
	if span.Repo == "" {
		span.Repo = a.newWorkRepository(ctx, taskID, opt)
	}
	usageSpanFailed(execution.ID, a.store.AddUsageSpan(ctx, span))
}

// noteStepUsage records that an agent went on to a step's work: one a step
// messaged or started, not one it stops.
func noteStepUsage(ctx context.Context, db *store.Store, stepType string, session *store.AgentSession, attemptID string) {
	if stepType == "agent.stop" || session == nil || session.ExecutionID == "" {
		return
	}
	usageSpanFailed(session.ExecutionID, db.AddUsageSpan(ctx, store.UsageSpan{ExecutionID: session.ExecutionID, StartedAt: time.Now(), AttemptID: attemptID}))
}

// reviewUsage is the attribution of a review loop's agent: its step (the
// newest waiting one of a type, else the step that opened the loop), and
// the task the pull requests are of.
func reviewUsage(ctx context.Context, db *store.Store, rec *store.ReviewLoop, pass int, role string, stepTypes ...string) store.UsageSpan {
	span := store.UsageSpan{LoopID: rec.ID, Pass: pass, Role: role, Repo: rec.Repo, RunID: rec.RunID}
	for _, task := range []string{rec.AuthorTask, rec.LinkedTask, rec.HostTask} {
		if span.TaskID == "" {
			span.TaskID = task
		}
	}
	if attempt := waitingReviewAttempt(ctx, db, rec.RunID, stepTypes...); attempt != nil {
		span.AttemptID = attempt.ID
	}
	return span
}

// waitingReviewAttempt is a run's newest waiting step of one of the types,
// nil when none waits. A wait for the operator (mode brief) is not one.
func waitingReviewAttempt(ctx context.Context, db *store.Store, runID string, types ...string) *store.WorkflowStepAttempt {
	if runID == "" {
		return nil
	}
	view, err := db.GetWorkflowRun(ctx, runID)
	if err != nil {
		return nil
	}
	gates := operatorGates(view.Steps)
	for i := len(view.Attempts) - 1; i >= 0; i-- {
		attempt := view.Attempts[i]
		if attempt.Status == WorkflowStepWaiting && slices.Contains(types, attempt.ExecutorType) && !gates[attempt.Path] {
			return &attempt
		}
	}
	return nil
}

// operatorGates are the paths of the steps that wait for the operator.
func operatorGates(steps []store.WorkflowStep) map[string]bool {
	gates := map[string]bool{}
	for _, step := range steps {
		var with struct {
			Mode string `json:"mode"`
		}
		if json.Unmarshal([]byte(step.ResolvedInputsJSON), &with) == nil && with.Mode == ReviewWaitModeBrief {
			gates[step.Path] = true
		}
	}
	return gates
}

// passUsage is a review pass's reviewer's attribution.
func (s *ReviewPassService) passUsage(ctx context.Context, loopID string, pass int) *store.UsageSpan {
	rec, err := s.db.GetReviewLoop(ctx, loopID)
	if err != nil {
		return nil
	}
	span := reviewUsage(ctx, s.db, rec, pass, store.UsageRoleReviewer, ReviewPassStepType, ReviewPassesStepType)
	return &span
}

// noteAuthorUsage records that a loop's author agent is now on the loop's
// work: its round of fixes, or while the steward watches, the steward's.
// Nothing for a run whose wait has not begun: that begins it.
func noteAuthorUsage(ctx context.Context, db *store.Store, rec *store.ReviewLoop) {
	if rec == nil || rec.AuthorTask == "" {
		return
	}
	session, err := db.GetAgentSessionInSlot(ctx, rec.AuthorTask, store.SlotMain)
	if err != nil || session.ExecutionID == "" {
		return
	}
	role := store.UsageRoleAuthor
	if stewarding(rec) {
		role = store.UsageRoleSteward
	}
	span := reviewUsage(ctx, db, rec, rec.Pass, role, ReviewWaitStepType, ReviewPassesStepType)
	if rec.RunID != "" && span.AttemptID == "" {
		return
	}
	span.ExecutionID, span.StartedAt = session.ExecutionID, time.Now()
	usageSpanFailed(session.ExecutionID, db.AddUsageSpan(ctx, span))
}

// noteAuthorDone records that a closed loop's author agent is back on its
// own work.
func noteAuthorDone(ctx context.Context, db *store.Store, rec *store.ReviewLoop) {
	if rec == nil || rec.AuthorTask == "" {
		return
	}
	session, err := db.GetAgentSessionInSlot(ctx, rec.AuthorTask, store.SlotMain)
	if err != nil || session.ExecutionID == "" {
		return
	}
	usageSpanFailed(session.ExecutionID, db.EndUsageLoop(ctx, session.ExecutionID, rec.ID, time.Now()))
}

// Waiting marks the author's usage as the wait's once it waits for the
// author (a round of fixes, or the steward's watch).
func (e reviewWaitExecutor) Waiting(ctx context.Context, attempt store.WorkflowStepAttempt) {
	db := e.steps.store()
	if db == nil {
		return
	}
	if rec, err := db.ReviewLoopForStep(ctx, attempt.RunID, ReviewLoopOpenStepID); err == nil {
		noteAuthorUsage(ctx, db, rec)
	}
}

// Waiting gives the pass's reviewers, started before the step was, its
// step: the reviewer slot's, and each review part's.
func (e reviewPassExecutor) Waiting(ctx context.Context, attempt store.WorkflowStepAttempt) {
	db := e.steps.store()
	if db == nil {
		return
	}
	rec, err := db.ReviewLoopForStep(ctx, attempt.RunID, ReviewLoopOpenStepID)
	if err != nil {
		return
	}
	slots := append([]string{SlotReviewer}, passPartSlots(ctx, db, rec.HostTask, rec.Pass)...)
	for _, slot := range slots {
		if session, err := db.GetAgentSessionInSlot(ctx, rec.ReviewerTask(), slot); err == nil && session.ExecutionID != "" {
			usageSpanFailed(session.ExecutionID, db.PlaceUsageSpan(ctx, session.ExecutionID, attempt.ID))
		}
	}
}
