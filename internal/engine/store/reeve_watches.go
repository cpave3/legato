package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// ReeveWatch is an agent the Reeve watches. ReeveTaskID is the session that
// asked; Events the comma-separated events it asked for ("" for all); Seen
// the watcher's own JSON record of what it last saw.
type ReeveWatch struct {
	TaskID      string `db:"task_id"`
	ReeveTaskID string `db:"reeve_task_id"`
	Events      string `db:"events"`
	Seen        string `db:"seen"`
	CreatedAt   string `db:"created_at"`
}

// WatchForReeve starts watching a task's agent for a Reeve session. A task
// already watched keeps what was seen, with the session and events now
// asked for.
func (s *Store) WatchForReeve(ctx context.Context, w ReeveWatch) error {
	if w.Seen == "" {
		w.Seen = "{}"
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO reeve_watches (task_id, reeve_task_id, events, seen) VALUES (?, ?, ?, ?)
		ON CONFLICT (task_id) DO UPDATE SET reeve_task_id = excluded.reeve_task_id, events = excluded.events`, w.TaskID, w.ReeveTaskID, w.Events, w.Seen)
	return err
}

// ListReeveWatches lists every watched task, oldest first.
func (s *Store) ListReeveWatches(ctx context.Context) ([]ReeveWatch, error) {
	var out []ReeveWatch
	err := s.db.SelectContext(ctx, &out, `SELECT task_id, reeve_task_id, events, seen, created_at FROM reeve_watches ORDER BY created_at, task_id`)
	return out, err
}

// GetReeveWatch is a task's watch; ErrNotFound for none.
func (s *Store) GetReeveWatch(ctx context.Context, taskID string) (*ReeveWatch, error) {
	var out ReeveWatch
	err := s.db.GetContext(ctx, &out, `SELECT task_id, reeve_task_id, events, seen, created_at FROM reeve_watches WHERE task_id = ?`, taskID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ReeveWatchEvent is something a watched agent did that the Reeve has not
// been told yet; Body is the watcher's JSON.
type ReeveWatchEvent struct {
	ID        int64  `db:"id"`
	TaskID    string `db:"task_id"`
	Body      string `db:"body"`
	CreatedAt string `db:"created_at"`
}

// QueueReeveWatchEvent keeps an event until the Reeve is told of it.
func (s *Store) QueueReeveWatchEvent(ctx context.Context, taskID, body string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO reeve_watch_events (task_id, body) VALUES (?, ?)`, taskID, body)
	return err
}

// ListReeveWatchEvents lists at most limit queued events, oldest first.
func (s *Store) ListReeveWatchEvents(ctx context.Context, limit int) ([]ReeveWatchEvent, error) {
	var out []ReeveWatchEvent
	err := s.db.SelectContext(ctx, &out, `SELECT id, task_id, body, created_at FROM reeve_watch_events ORDER BY id LIMIT ?`, limit)
	return out, err
}

// DeleteReeveWatchEventsThrough removes the queued events up to and
// including id: those the Reeve was told of.
func (s *Store) DeleteReeveWatchEventsThrough(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM reeve_watch_events WHERE id <= ?`, id)
	return err
}

// SetReeveWatchSeen records what the watcher reported of a task.
func (s *Store) SetReeveWatchSeen(ctx context.Context, taskID, seen string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE reeve_watches SET seen = ? WHERE task_id = ?`, seen, taskID)
	return err
}

// DeleteReeveWatch stops watching a task.
func (s *Store) DeleteReeveWatch(ctx context.Context, taskID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM reeve_watches WHERE task_id = ?`, taskID)
	return err
}

// TaskWorkedSince reports whether an execution for the task was working at
// any moment after since.
func (s *Store) TaskWorkedSince(ctx context.Context, taskID string, since time.Time) (bool, error) {
	var worked bool
	err := s.db.GetContext(ctx, &worked, `
		SELECT EXISTS (
			SELECT 1 FROM execution_activity a JOIN executions e ON e.id = a.execution_id
			WHERE e.task_id = ? AND a.state = 'working' AND (a.ended_at IS NULL OR a.ended_at > ?))`,
		taskID, formatExecutionTime(since))
	return worked, err
}

// TaskActivityMark is the newest spell of activity (working, waiting,
// error) of any of the task's executions, 0 for none. Going idle ends a
// spell and leaves the mark, so two equal marks mean the task did not work
// between them.
func (s *Store) TaskActivityMark(ctx context.Context, taskID string) (int64, error) {
	var mark int64
	err := s.db.GetContext(ctx, &mark, `
		SELECT COALESCE(MAX(a.id), 0) FROM execution_activity a JOIN executions e ON e.id = a.execution_id
		WHERE e.task_id = ?`, taskID)
	return mark, err
}

// HasReeveWatchEventKind reports whether any queued event, however far
// down the queue, is of kind (the "kind" of its JSON body).
func (s *Store) HasReeveWatchEventKind(ctx context.Context, kind string) (bool, error) {
	var found bool
	err := s.db.GetContext(ctx, &found, `SELECT EXISTS(SELECT 1 FROM reeve_watch_events WHERE json_extract(body, '$.kind') = ?)`, kind)
	return found, err
}

// ReeveWatchNews is what happened on a watched task: the events to queue, and
// what the watcher has now seen. Card is the card whose work item the events
// tell moved to Place, "" when they tell of none.
type ReeveWatchNews struct {
	TaskID string
	Bodies []string
	Seen   string
	Card   string
	Place  string
}

// QueueReeveWatchNews queues the events and records what was seen, both or
// neither; nothing for a task no longer watched. Every other watch that saw
// the same card has then seen it at Place, so none tells of that again.
func (s *Store) QueueReeveWatchNews(ctx context.Context, news ReeveWatchNews) error {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE reeve_watches SET seen = ? WHERE task_id = ?`, news.Seen, news.TaskID)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	for _, body := range news.Bodies {
		if _, err := tx.ExecContext(ctx, `INSERT INTO reeve_watch_events (task_id, body) VALUES (?, ?)`, news.TaskID, body); err != nil {
			return err
		}
	}
	if news.Card != "" {
		if _, err := tx.ExecContext(ctx, `
			UPDATE reeve_watches SET seen = json_set(seen, '$.work.place', ?)
			WHERE task_id <> ? AND json_extract(seen, '$.work.card') = ?`, news.Place, news.TaskID, news.Card); err != nil {
			return err
		}
	}
	return tx.Commit()
}
