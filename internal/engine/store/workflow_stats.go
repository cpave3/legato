package store

import (
	"context"
	"time"
)

// WorkflowRunMark is a run as the Workflows page counts it: its workflow,
// how it stands and when it started (RFC 3339, as WorkflowRun.CreatedAt).
type WorkflowRunMark struct {
	WorkflowName string `db:"workflow_name"`
	Status       string `db:"status"`
	CreatedAt    string `db:"created_at"`
}

// LatestWorkflowRuns is the newest run of each workflow that has run.
func (s *Store) LatestWorkflowRuns(ctx context.Context) ([]WorkflowRun, error) {
	var runs []WorkflowRun
	err := s.db.SelectContext(ctx, &runs, workflowRunSelect+` WHERE id IN (
		SELECT (SELECT id FROM workflow_runs latest WHERE latest.workflow_name = names.workflow_name ORDER BY created_at DESC, rowid DESC LIMIT 1)
		FROM (SELECT DISTINCT workflow_name FROM workflow_runs) names)`)
	return runs, err
}

// WorkflowRunsSince lists the runs started at or after since, oldest first.
func (s *Store) WorkflowRunsSince(ctx context.Context, since time.Time) ([]WorkflowRunMark, error) {
	var marks []WorkflowRunMark
	err := s.db.SelectContext(ctx, &marks, `SELECT workflow_name, status, created_at FROM workflow_runs
		WHERE created_at >= ? ORDER BY created_at, rowid`, since.UTC().Format(time.DateTime))
	return marks, err
}

// WorkflowRunCount is how many runs a workflow has had: in all, started at
// or after a time (Recent), and not yet ended (Active).
type WorkflowRunCount struct {
	Total  int `db:"total" json:"total"`
	Recent int `db:"recent" json:"recent"`
	Active int `db:"active" json:"active"`
}

// WorkflowRunCounts counts each workflow's runs in one aggregate over
// idx_workflow_runs_name, so a long history never loads a run. A child run
// counts under its own workflow.
func (s *Store) WorkflowRunCounts(ctx context.Context, since time.Time) (map[string]WorkflowRunCount, error) {
	var rows []struct {
		Name string `db:"workflow_name"`
		WorkflowRunCount
	}
	err := s.db.SelectContext(ctx, &rows, `SELECT workflow_name, COUNT(*) AS total,
		COALESCE(SUM(created_at >= ?), 0) AS recent,
		COALESCE(SUM(status NOT IN `+endedRunStatuses+`), 0) AS active
		FROM workflow_runs GROUP BY workflow_name`, since.UTC().Format(time.DateTime))
	if err != nil {
		return nil, err
	}
	counts := make(map[string]WorkflowRunCount, len(rows))
	for _, row := range rows {
		counts[row.Name] = row.WorkflowRunCount
	}
	return counts, nil
}
