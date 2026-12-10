package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/jmoiron/sqlx"
)

// LatestTaskWorkingDir returns the newest non-empty directory recorded by an
// execution attributed to the task.
func (s *Store) LatestTaskWorkingDir(ctx context.Context, taskID string) (string, error) {
	var dir string
	err := s.db.GetContext(ctx, &dir, `
		SELECT COALESCE(a.working_dir, e.working_dir)
		FROM executions e
		LEFT JOIN execution_activity a ON a.execution_id = e.id
		WHERE e.task_id = ?
		  AND COALESCE(a.working_dir, e.working_dir) != ''
		ORDER BY COALESCE(a.started_at, e.started_at) DESC LIMIT 1`, taskID)
	if err == sql.ErrNoRows {
		return "", ErrNotFound
	}
	return dir, err
}

// GetStateDurations returns execution-bounded activity durations attributed to a task.
func (s *Store) GetStateDurations(ctx context.Context, taskID string) (map[string]time.Duration, error) {
	batch, err := s.GetStateDurationsBatch(ctx, []string{taskID})
	if err != nil {
		return nil, err
	}
	if batch[taskID] == nil {
		return map[string]time.Duration{}, nil
	}
	return batch[taskID], nil
}

// AgentPlace is one agent's place: a task and its slot (SlotMain, or a
// named slot such as reviewer). An agents list row is one place's agent.
type AgentPlace struct {
	TaskID string
	Slot   string
}

// agentPlaceTask is the task an execution's agent ran on: its session's
// task, which an older row may not have recorded apart from its
// attribution.
const agentPlaceTask = `COALESCE(e.execution_task_id, e.task_id)`

// agentPlaceWhere picks one place's executions (task, task, slot): agentPlaceTask
// spelled as an OR of its two cases, so SQLite finds them by
// idx_executions_execution_task_slot and idx_executions_task_time instead of
// reading every execution. The unary + keeps the older rows' case off the
// execution_task_id index, where IS NULL would match every such row.
const agentPlaceWhere = `(e.execution_task_id = ? OR (+e.execution_task_id IS NULL AND e.task_id = ?)) AND e.slot = ?`

// GetStateTimeline returns the majority activity state in each bucket over
// the window, over every execution attributed to the task (all its slots).
func (s *Store) GetStateTimeline(ctx context.Context, taskID string, window time.Duration, buckets int) ([]string, error) {
	return s.stateTimeline(ctx, `e.task_id = ?`, []any{taskID}, window, buckets)
}

// GetAgentStateTimeline is GetStateTimeline for one agent: the executions of
// its task's slot only (LEG-1052).
func (s *Store) GetAgentStateTimeline(ctx context.Context, place AgentPlace, window time.Duration, buckets int) ([]string, error) {
	return s.stateTimeline(ctx, agentPlaceWhere, []any{place.TaskID, place.TaskID, placeSlot(place.Slot)}, window, buckets)
}

func placeSlot(slot string) string {
	if slot == "" {
		return SlotMain
	}
	return slot
}

func (s *Store) stateTimeline(ctx context.Context, where string, whereArgs []any, window time.Duration, buckets int) ([]string, error) {
	if buckets <= 0 {
		return []string{}, nil
	}
	now := time.Now().UTC()
	slotDuration := window / time.Duration(buckets)
	windowStart := now.Add(-window)

	var rows []timelineRow
	err := s.db.SelectContext(ctx, &rows, stateTimelineQuery(where), append(whereArgs, formatExecutionTime(now), formatExecutionTime(windowStart))...)
	if err != nil {
		return nil, err
	}
	return timelineBuckets(rows, now, windowStart, slotDuration, buckets), nil
}

// stateTimelineQuery is the activity of the executions where picks that
// overlaps a window: where's arguments, then the window's end and start.
func stateTimelineQuery(where string) string {
	return `
		SELECT a.state,
			CAST(strftime('%s', a.started_at) AS INTEGER) AS started_at,
			CAST(strftime('%s', MIN(COALESCE(a.ended_at, e.ended_at, datetime('now')), COALESCE(e.ended_at, datetime('now')))) AS INTEGER) AS ended_at
		FROM execution_activity a
		JOIN executions e ON e.id = a.execution_id
		WHERE ` + where + ` AND a.started_at < ?
		  AND MIN(COALESCE(a.ended_at, e.ended_at, datetime('now')), COALESCE(e.ended_at, datetime('now'))) > ?
		ORDER BY a.started_at`
}

type timelineRow struct {
	State     string `db:"state"`
	StartedAt int64  `db:"started_at"`
	EndedAt   int64  `db:"ended_at"`
}

// timelineBuckets is the majority state of rows in each bucket.
func timelineBuckets(rows []timelineRow, now, windowStart time.Time, slotDuration time.Duration, buckets int) []string {
	type slotAcc struct{ working, waiting, failed time.Duration }
	acc := make([]slotAcc, buckets)
	for _, row := range rows {
		start := time.Unix(row.StartedAt, 0)
		end := time.Unix(row.EndedAt, 0)
		for i := range acc {
			slotStart := windowStart.Add(time.Duration(i) * slotDuration)
			slotEnd := slotStart.Add(slotDuration)
			effectiveStart, effectiveEnd := start, end
			if effectiveStart.Before(slotStart) {
				effectiveStart = slotStart
			}
			if effectiveEnd.After(slotEnd) {
				effectiveEnd = slotEnd
			}
			if !effectiveEnd.After(effectiveStart) {
				continue
			}
			switch row.State {
			case ActivityWorking:
				acc[i].working += effectiveEnd.Sub(effectiveStart)
			case ActivityWaiting:
				acc[i].waiting += effectiveEnd.Sub(effectiveStart)
			case ActivityError:
				acc[i].failed += effectiveEnd.Sub(effectiveStart)
			}
		}
	}
	result := make([]string, buckets)
	for i := range acc {
		switch {
		case acc[i].failed > 0 && acc[i].failed >= acc[i].waiting && acc[i].failed >= acc[i].working:
			result[i] = ActivityError
		case acc[i].waiting > 0 && acc[i].waiting >= acc[i].working:
			result[i] = ActivityWaiting
		case acc[i].working > 0:
			result[i] = ActivityWorking
		}
	}
	return result
}

func (s *Store) GetStateDurationsBatch(ctx context.Context, taskIDs []string) (map[string]map[string]time.Duration, error) {
	if len(taskIDs) == 0 {
		return map[string]map[string]time.Duration{}, nil
	}
	query, args, err := sqlx.In(`
		SELECT e.task_id, a.state,
			CAST(ROUND(SUM(MAX(0,
				(julianday(MIN(COALESCE(a.ended_at, e.ended_at, datetime('now')), COALESCE(e.ended_at, datetime('now')))) - julianday(a.started_at)) * 86400
			))) AS INTEGER) AS total_seconds
		FROM execution_activity a
		JOIN executions e ON e.id = a.execution_id
		WHERE e.task_id IN (?)
		GROUP BY e.task_id, a.state`, taskIDs)
	if err != nil {
		return nil, err
	}
	query = s.db.Rebind(query)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]map[string]time.Duration)
	for rows.Next() {
		var taskID, state string
		var seconds int64
		if err := rows.Scan(&taskID, &state, &seconds); err != nil {
			return nil, err
		}
		if result[taskID] == nil {
			result[taskID] = map[string]time.Duration{}
		}
		result[taskID][state] = time.Duration(seconds) * time.Second
	}
	return result, rows.Err()
}

// GetAgentStateDurationsBatch is GetStateDurationsBatch for agents: each
// place's durations come from the executions of its task's slot only, so a
// reviewer's time is its own and not its card's main agent's (LEG-1052). A
// place with no activity is left out.
func (s *Store) GetAgentStateDurationsBatch(ctx context.Context, places []AgentPlace) (map[AgentPlace]map[string]time.Duration, error) {
	result := make(map[AgentPlace]map[string]time.Duration)
	if len(places) == 0 {
		return result, nil
	}
	wanted := make(map[AgentPlace]bool, len(places))
	taskIDs := make([]string, 0, len(places))
	for _, place := range places {
		place.Slot = placeSlot(place.Slot)
		if !wanted[place] {
			wanted[place] = true
			taskIDs = append(taskIDs, place.TaskID)
		}
	}
	query, args, err := agentStateDurationsQuery(taskIDs)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, s.db.Rebind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var place AgentPlace
		var state string
		var seconds int64
		if err := rows.Scan(&place.TaskID, &place.Slot, &state, &seconds); err != nil {
			return nil, err
		}
		if !wanted[place] {
			continue
		}
		if result[place] == nil {
			result[place] = map[string]time.Duration{}
		}
		result[place][state] = time.Duration(seconds) * time.Second
	}
	return result, rows.Err()
}

// agentStateDurationsQuery is the time in each state of the executions of
// the tasks' places, by place: agentPlaceTask spelled as an OR of its two
// cases, as agentPlaceWhere is, so its executions are found by index.
func agentStateDurationsQuery(taskIDs []string) (string, []any, error) {
	return sqlx.In(`
		SELECT `+agentPlaceTask+` AS place_task, e.slot, a.state,
			CAST(ROUND(SUM(MAX(0,
				(julianday(MIN(COALESCE(a.ended_at, e.ended_at, datetime('now')), COALESCE(e.ended_at, datetime('now')))) - julianday(a.started_at)) * 86400
			))) AS INTEGER) AS total_seconds
		FROM execution_activity a
		JOIN executions e ON e.id = a.execution_id
		WHERE e.execution_task_id IN (?) OR (+e.execution_task_id IS NULL AND e.task_id IN (?))
		GROUP BY place_task, e.slot, a.state`, taskIDs, taskIDs)
}
