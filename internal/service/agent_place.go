package service

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/cpave3/legato/internal/engine/gitrepo"
	"github.com/cpave3/legato/internal/engine/store"
)

// agentPlace is where an agent works, for readers of its checkout.
type agentPlace struct {
	// Dir is where its execution started, else the directory the task last
	// recorded; "" when neither is known.
	Dir string
	// Execution is its session's, nil when none is recorded.
	Execution *store.Execution
	// TaskID is the task its work concerns: its card.
	TaskID string
}

func agentPlaceOf(ctx context.Context, db *store.Store, taskID string) (agentPlace, error) {
	place := agentPlace{TaskID: taskID}
	session, err := db.GetAgentSessionByTaskID(ctx, taskID)
	if errors.Is(err, store.ErrNotFound) {
		return place, nil
	}
	if err != nil {
		return place, err
	}
	if session.ExecutionID != "" {
		execution, err := db.GetExecution(ctx, session.ExecutionID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return place, err
		}
		if err == nil {
			place.Execution = execution
			if execution.TaskID != "" {
				place.TaskID = execution.TaskID
			}
			if execution.WorkingDir != "" {
				place.Dir = execution.WorkingDir
				return place, nil
			}
		}
	}
	task, err := db.GetTask(ctx, taskID)
	if errors.Is(err, store.ErrNotFound) {
		return place, nil
	}
	if err != nil {
		return place, err
	}
	codeContext, err := store.ParseCodeContext(task.CodeContext)
	if err != nil {
		return place, fmt.Errorf("parsing task code context: %w", err)
	}
	if codeContext != nil {
		place.Dir = codeContext.WorkingDir
	}
	return place, nil
}

// startHead is the commit checked out where an agent starts, read as git's
// files; "" outside a git checkout or when it cannot be read.
func startHead(workDir string) string {
	if workDir == "" {
		return ""
	}
	_, commit, err := gitrepo.HeadOf(workDir)
	if err != nil && !errors.Is(err, gitrepo.ErrNoCheckout) {
		log.Printf("the commit checked out in %s: %v", workDir, err)
	}
	return commit
}
