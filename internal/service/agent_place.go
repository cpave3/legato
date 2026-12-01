package service

import (
	"cmp"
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

// agentPlaceOf finds where the agent of an agent ID works: a task's, or a
// named slot's.
func agentPlaceOf(ctx context.Context, db *store.Store, agentID string) (agentPlace, error) {
	taskID, slot := SplitAgentID(agentID)
	place := agentPlace{TaskID: taskID}
	session, err := slotSession(ctx, db, agentID)
	if errors.Is(err, store.ErrNotFound) {
		return place, nil
	}
	if err != nil {
		return place, err
	}
	execution, err := db.GetExecution(ctx, session.ExecutionID)
	switch {
	case err == nil:
		place.Execution, place.Dir = execution, execution.WorkingDir
		place.TaskID = cmp.Or(execution.TaskID, taskID)
	case !errors.Is(err, store.ErrNotFound):
		return place, err
	}
	// What the task last recorded is its main slot's.
	if place.Dir == "" && !IsNamedSlot(slot) {
		place.Dir, err = recordedWorkingDir(ctx, db, taskID)
		return place, err
	}
	return place, nil
}

// recordedWorkingDir is the directory a task last recorded, "" for none.
func recordedWorkingDir(ctx context.Context, db *store.Store, taskID string) (string, error) {
	task, err := db.GetTask(ctx, taskID)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	codeContext, err := store.ParseCodeContext(task.CodeContext)
	if err != nil {
		return "", fmt.Errorf("parsing task code context: %w", err)
	}
	if codeContext == nil {
		return "", nil
	}
	return codeContext.WorkingDir, nil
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
