package store

import (
	"context"
	"time"
)

// RunningAgent is a running agent as it weighs on the machine.
type RunningAgent struct {
	Slot     string `db:"slot"`
	Activity string `db:"activity"`
	// Starting is true for one started lately that has reported nothing
	// yet: an idle activity says nothing of it.
	Starting bool `db:"starting"`
}

// RunningAgents lists the running agents of every slot, the Reeve left out.
// One that has reported nothing is starting when it started at or after
// startingSince.
func (s *Store) RunningAgents(ctx context.Context, startingSince time.Time) ([]RunningAgent, error) {
	var agents []RunningAgent
	// Any of these is a report: a state plugin or mod owns the state, a
	// turn ended, or the execution had an activity.
	err := s.db.SelectContext(ctx, &agents, `
		SELECT a.slot, a.activity,
			(a.started_at >= ? AND a.activity = '' AND a.hook_source = '' AND a.turn_ended_at = ''
				AND NOT EXISTS (SELECT 1 FROM executions e JOIN execution_activity ea ON ea.execution_id = e.id WHERE e.agent_session_id = a.id)) AS starting
		FROM agent_sessions a
		WHERE a.status = 'running'
			AND NOT EXISTS (SELECT 1 FROM tasks t WHERE t.id = a.task_id AND t.kind = '`+TaskKindReeve+`')`,
		startingSince.UTC().Format("2006-01-02 15:04:05"))
	return agents, err
}

// StartCount is how many executions one start kind began.
type StartCount struct {
	Kind string `db:"start_kind"`
	// Count are those since the query's since, Recent those since its recent.
	Count  int `db:"count"`
	Recent int `db:"recent"`
}

// CountStarts counts the executions begun at or after since by what started
// them, and of those the ones at or after recent. Executions from before
// start kinds were recorded are left out.
func (s *Store) CountStarts(ctx context.Context, since, recent time.Time) ([]StartCount, error) {
	var counts []StartCount
	err := s.db.SelectContext(ctx, &counts, `
		SELECT start_kind, COUNT(*) AS count, COALESCE(SUM(started_at >= ?), 0) AS recent
		FROM executions WHERE started_at >= ? AND start_kind != ''
		GROUP BY start_kind ORDER BY start_kind`, formatExecutionTime(recent), formatExecutionTime(since))
	return counts, err
}
