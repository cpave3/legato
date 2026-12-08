package store

import (
	"context"
	"fmt"
)

// The eval marks are task metadata under legato (the service's EvalMarkKey
// and EvalShadowMarkKey). A mark that is there and neither null nor false
// marks its task.
const evalMarked = `(json_valid(t.metadata) AND (
	COALESCE(json_type(t.metadata, '$.legato.eval'), 'null') NOT IN ('null', 'false')
	OR COALESCE(json_type(t.metadata, '$.legato.eval_shadow'), 'null') NOT IN ('null', 'false')))`

// evalRuns are the runs whose own task is marked, and every run they call,
// at any depth.
const evalRuns = `WITH RECURSIVE marked_runs(id) AS (
	SELECT r.id FROM workflow_runs r JOIN tasks t ON t.id = r.task_id WHERE ` + evalMarked + `
	UNION SELECT c.id FROM workflow_runs c JOIN marked_runs m ON c.parent_run_id = m.id)`

// EvalMarked is every eval task, run and execution: the tasks marked, the
// runs whose own task is marked or that a marked run called (at any depth),
// those runs' own tasks, and the executions that run on, concern or were
// started by any of them, or that carry an eval mark of their own
// (SetExecutionEvalMark).
type EvalMarked struct {
	Tasks      []string
	Runs       []string
	Executions []string
}

// ListEvalMarked reads every eval task and run at once.
func (s *Store) ListEvalMarked(ctx context.Context) (EvalMarked, error) {
	var out EvalMarked
	if err := s.db.SelectContext(ctx, &out.Runs, evalRuns+` SELECT id FROM marked_runs ORDER BY id`); err != nil {
		return EvalMarked{}, fmt.Errorf("list eval runs: %w", err)
	}
	err := s.db.SelectContext(ctx, &out.Tasks, evalRuns+`
		SELECT t.id FROM tasks t WHERE `+evalMarked+`
		UNION SELECT r.task_id FROM workflow_runs r JOIN marked_runs m ON m.id = r.id WHERE COALESCE(r.task_id, '') != ''
		ORDER BY 1`)
	if err != nil {
		return EvalMarked{}, fmt.Errorf("list eval tasks: %w", err)
	}
	err = s.db.SelectContext(ctx, &out.Executions, evalRuns+`,
		eval_tasks(id) AS (SELECT t.id FROM tasks t WHERE `+evalMarked+` UNION SELECT r.task_id FROM workflow_runs r JOIN marked_runs m ON m.id = r.id)
		SELECT e.id FROM executions e WHERE e.execution_task_id IN (SELECT id FROM eval_tasks) OR e.task_id IN (SELECT id FROM eval_tasks)
			OR e.workflow_run_id IN (SELECT id FROM marked_runs) OR e.eval_mark != '' ORDER BY e.id`)
	if err != nil {
		return EvalMarked{}, fmt.Errorf("list eval executions: %w", err)
	}
	return out, nil
}

// TaskEvalMarked says a task is an eval task: marked itself, or the own
// task of a run a marked run called.
func (s *Store) TaskEvalMarked(ctx context.Context, taskID string) (bool, error) {
	if taskID == "" {
		return false, nil
	}
	var marked bool
	err := s.db.GetContext(ctx, &marked, `WITH RECURSIVE up(id, parent) AS (
			SELECT id, COALESCE(parent_run_id, '') FROM workflow_runs WHERE task_id = ?
			UNION SELECT r.id, COALESCE(r.parent_run_id, '') FROM workflow_runs r JOIN up ON r.id = up.parent)
		SELECT EXISTS(SELECT 1 FROM tasks t WHERE (t.id = ? OR t.id IN (SELECT r.task_id FROM workflow_runs r JOIN up ON r.id = up.id)) AND `+evalMarked+`)`,
		taskID, taskID)
	return marked, err
}

// RunEvalMarked says a run is an eval run: its own task is marked, or it was
// called by an eval run.
func (s *Store) RunEvalMarked(ctx context.Context, runID string) (bool, error) {
	if runID == "" {
		return false, nil
	}
	var marked bool
	err := s.db.GetContext(ctx, &marked, `WITH RECURSIVE up(id, parent) AS (
			SELECT id, COALESCE(parent_run_id, '') FROM workflow_runs WHERE id = ?
			UNION SELECT r.id, COALESCE(r.parent_run_id, '') FROM workflow_runs r JOIN up ON r.id = up.parent)
		SELECT EXISTS(SELECT 1 FROM tasks t WHERE t.id IN (SELECT r.task_id FROM workflow_runs r JOIN up ON r.id = up.id) AND `+evalMarked+`)`,
		runID)
	return marked, err
}

// EvalTrialTasks lists the tasks whose legato.eval mark names a trial: a
// pure trial's fixture task (LEG-926).
func (s *Store) EvalTrialTasks(ctx context.Context, trial string) ([]string, error) {
	var ids []string
	err := s.db.SelectContext(ctx, &ids, `SELECT t.id FROM tasks t
		WHERE json_valid(t.metadata) AND json_extract(t.metadata, '$.legato.eval.trial') = ? ORDER BY t.id`, trial)
	return ids, err
}
