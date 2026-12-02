package service

import (
	"context"

	"github.com/cpave3/legato/internal/engine/store"
)

// WorkflowCompletionChecker is an executor that checks an agent's
// completion of its step before Legato records it (LEG-762). It returns
// the outputs to record, which may add its own to those collected, or
// refuses the completion with *WorkflowCompletionRefused: the attempt
// still waits for its agent, which reads the reason as the error of
// `legato workflow step complete`, fixes it and completes again. Any other
// error is the host's own and records nothing either.
//
// The refine steps use it: a critic's findings file must read, and an
// author's answer must be in the artifact, not in a reply.
type WorkflowCompletionChecker interface {
	CheckCompletion(ctx context.Context, attempt store.WorkflowStepAttempt, outputs map[string]any) (map[string]any, error)
}

// WorkflowCompletionRefused is a completion its step's executor refused
// back to the agent.
type WorkflowCompletionRefused struct {
	Reason string
}

func (e *WorkflowCompletionRefused) Error() string {
	return "Legato refused this completion of the step: " + e.Reason + ". Fix that, then complete the step again"
}

// checkCompletion asks the attempt's executor, when it checks completions,
// for the outputs to record. A refused completion leaves no collected
// files behind, unless they were kept for a held step.
func (s *WorkflowService) checkCompletion(ctx context.Context, attempt store.WorkflowStepAttempt, outputs map[string]any) (map[string]any, error) {
	checker, ok := s.executors[attempt.ExecutorType].(WorkflowCompletionChecker)
	if !ok {
		return outputs, nil
	}
	checked, err := checker.CheckCompletion(ctx, attempt, outputs)
	if err == nil {
		return checked, nil
	}
	if hold, holdErr := s.store.WorkflowStepHoldOf(ctx, attempt.ID); holdErr == nil && hold == nil {
		if removed, removeErr := s.store.ReplaceWorkflowArtifacts(ctx, attempt.ID, nil); removeErr == nil {
			removeManagedFiles(removed)
		}
	}
	return nil, err
}
