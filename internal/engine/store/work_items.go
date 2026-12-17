package store

import (
	"context"
	"database/sql"
	"slices"
	"strconv"
	"time"

	"github.com/jmoiron/sqlx"
)

// The state engine's tables (LEG-739), and the rows its facts are copied
// from. What state an item is in is internal/service/work_state.go's alone.

// WorkItemRow is the last state worked out of a work item.
type WorkItemRow struct {
	TaskID         string `db:"task_id"`
	State          string `db:"state"`
	Lane           string `db:"lane"`
	Reason         string `db:"reason"`
	Rule           string `db:"rule"`
	ResultJSON     string `db:"result_json"`
	Revision       int64  `db:"revision"`
	LastProgressAt string `db:"last_progress_at"`
	AsOf           string `db:"as_of"`
	SourcesJSON    string `db:"sources_json"`
}

// WorkStateChange is a change of an item's state, and what caused it: ""
// for a state it came from nothing, or went to nothing.
type WorkStateChange struct {
	ID        int64  `db:"id" json:"id"`
	TaskID    string `db:"task_id" json:"task_id"`
	FromState string `db:"from_state" json:"from_state"`
	ToState   string `db:"to_state" json:"to_state"`
	Reason    string `db:"reason" json:"reason"`
	Cause     string `db:"cause" json:"cause"`
	At        string `db:"at" json:"at"`
	// Decision is the decision a line is of, "" for a change of state; Event
	// what became of it, and Since since when it could be decided.
	Decision string `db:"decision" json:"decision,omitempty"`
	Event    string `db:"event" json:"event,omitempty"`
	Since    string `db:"since" json:"since,omitempty"`
}

// WorkItemsWrite is the rows that changed, the items that are gone, the
// changes of state among them, and what they no longer wait for.
type WorkItemsWrite struct {
	Changed []WorkItemRow
	Gone    []string
	Log     []WorkStateChange
	// Met are the declared conditions that came true, at MetAt.
	Met   []int64
	MetAt time.Time
	// Unparked are the items that work began on again.
	Unparked []string
	// Acted are the presses (work_acts) whose decision ended, or that waited
	// long enough.
	Acted []int64
}

const workItemSelect = `SELECT task_id, state, lane, reason, rule, result_json, revision, last_progress_at, as_of, sources_json FROM work_items`

// ListWorkItems are the items of the given tasks, every item for nil.
func (s *Store) ListWorkItems(ctx context.Context, taskIDs []string) ([]WorkItemRow, error) {
	if taskIDs == nil {
		return selectAllWork[WorkItemRow](ctx, s, workItemSelect+` ORDER BY task_id`)
	}
	return selectWork[WorkItemRow](ctx, s, workItemSelect+` WHERE task_id IN (?) ORDER BY task_id`, taskIDs)
}

// GetWorkItem is one item; ErrNotFound for none.
func (s *Store) GetWorkItem(ctx context.Context, taskID string) (*WorkItemRow, error) {
	rows, err := s.ListWorkItems(ctx, []string{taskID})
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return &rows[0], nil
}

// NewestWorkItem is when the row written last was, "" for none.
func (s *Store) NewestWorkItem(ctx context.Context) (string, error) {
	var at sql.NullString
	err := s.db.GetContext(ctx, &at, `SELECT MAX(as_of) FROM work_items`)
	return at.String, err
}

// workRevisionKey counts the writes of work_items, so a revision is never
// given twice.
const workRevisionKey = "work.revision"

// WorkRevision is the revision of the last write of work_items.
func (s *Store) WorkRevision(ctx context.Context) (int64, error) {
	value, err := s.GetInstanceValue(ctx, workRevisionKey)
	if err != nil || value == "" {
		return 0, err
	}
	return strconv.ParseInt(value, 10, 64)
}

// ApplyWorkItems makes a write in one transaction, and gives its revision,
// which the rows that changed get. Nothing to write writes nothing, and a log
// or a met condition alone, of rows that have it already, takes no revision.
func (s *Store) ApplyWorkItems(ctx context.Context, write WorkItemsWrite) (int64, error) {
	if len(write.Changed) == 0 && len(write.Gone) == 0 {
		if err := s.applyBesideWorkItems(ctx, write); err != nil {
			return 0, err
		}
		return s.WorkRevision(ctx)
	}
	var revision int64
	err := withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		if err := tx.GetContext(ctx, &revision, `INSERT INTO instance_values (key, value) VALUES (?, '1')
			ON CONFLICT (key) DO UPDATE SET value = CAST(CAST(value AS INTEGER) + 1 AS TEXT) RETURNING CAST(value AS INTEGER)`, workRevisionKey); err != nil {
			return err
		}
		// A row takes the place of the one its task had.
		gone := slices.Clone(write.Gone)
		for i := range write.Changed {
			write.Changed[i].Revision = revision
			gone = append(gone, write.Changed[i].TaskID)
		}
		for _, id := range gone {
			if _, err := tx.ExecContext(ctx, `DELETE FROM work_items WHERE task_id = ?`, id); err != nil {
				return err
			}
		}
		if err := insertWork(ctx, tx, `INSERT INTO work_items (task_id, state, lane, reason, rule, result_json, revision, last_progress_at, as_of, sources_json)
			VALUES (:task_id, :state, :lane, :reason, :rule, :result_json, :revision, :last_progress_at, :as_of, :sources_json)`, write.Changed); err != nil {
			return err
		}
		return besideWorkItems(ctx, tx, write)
	})
	return revision, err
}

const insertWorkStateLog = `INSERT INTO work_state_log (task_id, from_state, to_state, reason, cause, at, decision, event, since)
	VALUES (:task_id, :from_state, :to_state, :reason, :cause, :at, :decision, :event, :since)`

// applyBesideWorkItems makes the parts of a write that are no rows of
// work_items; none writes nothing.
func (s *Store) applyBesideWorkItems(ctx context.Context, write WorkItemsWrite) error {
	if len(write.Log)+len(write.Met)+len(write.Unparked)+len(write.Acted) == 0 {
		return nil
	}
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error { return besideWorkItems(ctx, tx, write) })
}

func besideWorkItems(ctx context.Context, tx *sqlx.Tx, write WorkItemsWrite) error {
	if err := meetWorkConditions(ctx, tx, write.Met, write.MetAt); err != nil {
		return err
	}
	for _, id := range write.Unparked {
		if _, err := tx.ExecContext(ctx, `DELETE FROM work_parks WHERE task_id = ?`, id); err != nil {
			return err
		}
	}
	for _, id := range write.Acted {
		if _, err := tx.ExecContext(ctx, `DELETE FROM work_acts WHERE id = ?`, id); err != nil {
			return err
		}
	}
	return insertWork(ctx, tx, insertWorkStateLog, write.Log)
}

func insertWork[T any](ctx context.Context, tx *sqlx.Tx, query string, rows []T) error {
	for _, row := range rows {
		if _, err := tx.NamedExecContext(ctx, query, row); err != nil {
			return err
		}
	}
	return nil
}

// ListWorkStateLog is an item's changes of state, newest first, without the
// lines that are of a decision.
func (s *Store) ListWorkStateLog(ctx context.Context, taskID string, limit int) ([]WorkStateChange, error) {
	changes := []WorkStateChange{}
	err := s.db.SelectContext(ctx, &changes, `SELECT id, task_id, from_state, to_state, reason, cause, at, decision, event, since FROM work_state_log
		WHERE task_id = ? AND decision = '' ORDER BY id DESC LIMIT ?`, taskID, limit)
	return changes, err
}

// PruneWorkStateLog drops the changes logged, and the conditions cleared,
// before a time.
func (s *Store) PruneWorkStateLog(ctx context.Context, before time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM work_state_log WHERE at < ?1; DELETE FROM work_conditions WHERE cleared_at <> '' AND cleared_at < ?1; DELETE FROM work_stall_acts WHERE at < ?1`, before.UTC().Format(time.RFC3339))
	return err
}

// workChunk is how many IDs one query of the facts names: SQLite takes a
// bounded number of variables.
const workChunk = 5000

// selectWork is selectIn over any number of IDs; args are those after them.
func selectWork[T any](ctx context.Context, s *Store, query string, ids []string, args ...any) ([]T, error) {
	var out []T
	for chunk := range slices.Chunk(ids, workChunk) {
		var found []T
		if err := s.selectIn(ctx, &found, query, chunk, args...); err != nil {
			return nil, err
		}
		out = append(out, found...)
	}
	return out, nil
}

// selectAllWork is one query's rows.
func selectAllWork[T any](ctx context.Context, s *Store, query string, args ...any) ([]T, error) {
	rows := []T{}
	if err := s.db.SelectContext(ctx, &rows, query, args...); err != nil {
		return nil, err
	}
	return rows, nil
}

// WorkCard is a card, not archived. EnteredAt is when it came into its
// column ("" when no move was recorded).
type WorkCard struct {
	ID        string `db:"id"`
	Title     string `db:"title"`
	Column    string `db:"status"`
	Provider  string `db:"provider"`
	RemoteID  string `db:"remote_id"`
	Ephemeral bool   `db:"ephemeral"`
	CreatedAt string `db:"created_at"`
	EnteredAt string `db:"entered_at"`
	// RemoteMeta is what the last sync of its ticket said.
	RemoteMeta *string `db:"remote_meta"`
}

// ListWorkCards are the given tasks that are not archived.
func (s *Store) ListWorkCards(ctx context.Context, ids []string) ([]WorkCard, error) {
	return selectWork[WorkCard](ctx, s, `SELECT t.id, t.title, t.status, COALESCE(t.provider, '') AS provider, COALESCE(t.remote_id, '') AS remote_id,
			t.ephemeral, t.created_at, t.remote_meta,
			COALESCE((SELECT MAX(m.created_at) FROM task_transitions m WHERE m.task_id = t.id AND m.to_column = t.status), '') AS entered_at
		FROM tasks t WHERE t.archived_at IS NULL AND t.id IN (?)`, ids)
}

// ListWorkLinksOfTasks are the links of any number of tasks.
func (s *Store) ListWorkLinksOfTasks(ctx context.Context, taskIDs []string) ([]WorkLink, error) {
	return selectWork[WorkLink](ctx, s, workLinkSelect+` WHERE task_id IN (?) ORDER BY kind, thread_id`, taskIDs)
}

// WorkRunRow is a run as its facts have it.
type WorkRunRow struct {
	ID          string `db:"id"`
	Workflow    string `db:"workflow_name"`
	Title       string `db:"workflow_title"`
	Status      string `db:"status"`
	CurrentStep string `db:"current_step_id"`
	ParentRunID string `db:"parent_run_id"`
	Error       string `db:"error"`
	CreatedAt   string `db:"created_at"`
	CompletedAt string `db:"completed_at"`
	// ProgressAt is when a step of it last started or ended.
	ProgressAt string `db:"progress_at"`
}

// ListWorkRunRows are the given runs, oldest first.
func (s *Store) ListWorkRunRows(ctx context.Context, ids []string) ([]WorkRunRow, error) {
	return selectWork[WorkRunRow](ctx, s, `SELECT r.id, r.workflow_name, r.workflow_title, r.status, r.current_step_id, COALESCE(r.parent_run_id, '') AS parent_run_id,
			r.error, r.created_at, COALESCE(r.completed_at, '') AS completed_at,
			COALESCE((SELECT MAX(MAX(COALESCE(p.started_at, ''), COALESCE(p.completed_at, ''))) FROM workflow_steps p WHERE p.run_id = r.id), '') AS progress_at
		FROM workflow_runs r WHERE r.id IN (?) ORDER BY r.created_at, r.rowid`, ids)
}

// WorkLoopIDsOfPRs are the loops that have one of the pull requests
// (owner/name#number, lower case) as a layer.
func (s *Store) WorkLoopIDsOfPRs(ctx context.Context, ids []string) ([]string, error) {
	return selectWork[string](ctx, s, `SELECT DISTINCT p.loop_id FROM review_loop_prs p JOIN review_loops l ON l.id = p.loop_id
		WHERE lower(l.repo) || '#' || p.number IN (?)`, ids)
}

// ApprovedWorkLoopIDsOfPRs are those of them that ended approved.
func (s *Store) ApprovedWorkLoopIDsOfPRs(ctx context.Context, ids []string) ([]string, error) {
	return selectWork[string](ctx, s, `SELECT DISTINCT p.loop_id FROM review_loop_prs p JOIN review_loops l ON l.id = p.loop_id
		WHERE l.outcome = 'approved' AND lower(l.repo) || '#' || p.number IN (?)`, ids)
}

// WorkLoopIDsSince are those of the loops that are open, or closed at or
// after since.
func (s *Store) WorkLoopIDsSince(ctx context.Context, ids []string, since time.Time) ([]string, error) {
	return selectWork[string](ctx, s, `SELECT id FROM review_loops WHERE id IN (?) AND (state = 'open' OR closed_at >= ?)`, ids, since.UTC().Format(time.RFC3339))
}

// ListReviewLoopsByID are the given loops, oldest first.
func (s *Store) ListReviewLoopsByID(ctx context.Context, ids []string) ([]ReviewLoop, error) {
	return selectWork[ReviewLoop](ctx, s, `SELECT * FROM review_loops WHERE id IN (?) ORDER BY created_at, id`, ids)
}

// ListLayersOfReviewLoops are the layers of the given loops, in stack order.
func (s *Store) ListLayersOfReviewLoops(ctx context.Context, ids []string) ([]ReviewLoopPR, error) {
	return selectWork[ReviewLoopPR](ctx, s, `SELECT * FROM review_loop_prs WHERE loop_id IN (?) ORDER BY loop_id, position`, ids)
}

// WorkPassRow is a pass of a loop as its facts have it.
type WorkPassRow struct {
	LoopID    string `db:"loop_id"`
	Pass      int    `db:"pass"`
	State     string `db:"state"`
	Verdict   string `db:"verdict"`
	Reason    string `db:"reason"`
	StartedAt string `db:"started_at"`
	EndedAt   string `db:"ended_at"`
	// Pins are its layers as it pinned and posted them.
	Pins ReviewLoopPins `db:"pins"`
}

// ListWorkPassRows are the passes of the given loops, in order.
func (s *Store) ListWorkPassRows(ctx context.Context, loopIDs []string) ([]WorkPassRow, error) {
	return selectWork[WorkPassRow](ctx, s, `SELECT loop_id, pass, state, verdict, reason, started_at, ended_at, pins FROM review_loop_passes
		WHERE loop_id IN (?) ORDER BY loop_id, pass`, loopIDs)
}

// WorkBriefRow is a review brief as its facts have it. Newest says it is
// its loop's newest written one, ready or stale, as the review queue has it
// (ListQueuedReviewBriefs): one being written, or failed, is not yet.
type WorkBriefRow struct {
	ID        string `db:"id"`
	LoopID    string `db:"loop_id"`
	Revision  int    `db:"revision"`
	State     string `db:"state"`
	EndedAt   string `db:"ended_at"`
	QueueDone bool   `db:"queue_done"`
	Newest    bool   `db:"newest"`
}

// ListWorkBriefRows are the given briefs, oldest revision first.
func (s *Store) ListWorkBriefRows(ctx context.Context, ids []string) ([]WorkBriefRow, error) {
	return selectWork[WorkBriefRow](ctx, s, `SELECT b.id, b.loop_id, b.revision, b.state, b.ended_at, b.queue_done_at <> '' AS queue_done,
			b.revision = COALESCE((SELECT MAX(x.revision) FROM review_briefs x WHERE x.loop_id = b.loop_id AND x.state IN ('`+ReviewBriefReady+`', '`+ReviewBriefStale+`')), 0) AS newest
		FROM review_briefs b WHERE b.id IN (?) ORDER BY b.loop_id, b.revision`, ids)
}

// WorkPlanRow is a plan as its facts have it.
type WorkPlanRow struct {
	ID        string `db:"id"`
	TaskID    string `db:"task_id"`
	Title     string `db:"title"`
	Status    string `db:"status"`
	Revision  int    `db:"latest_revision"`
	UpdatedAt string `db:"updated_at"`
}

// ListWorkPlanRows are the given plans, oldest first.
func (s *Store) ListWorkPlanRows(ctx context.Context, ids []string) ([]WorkPlanRow, error) {
	return selectWork[WorkPlanRow](ctx, s, `SELECT id, task_id, title, status, latest_revision, updated_at FROM plans WHERE id IN (?) ORDER BY created_at, id`, ids)
}

// WorkDesignRow is a design of a card (LEG-768): it waits for the operator's
// verdict while proposed, as a plan does.
type WorkDesignRow struct {
	ID           string `db:"id"`
	TaskID       string `db:"task_id"`
	Title        string `db:"title"`
	Status       string `db:"status"`
	Revision     int    `db:"latest_revision"`
	AuthorTaskID string `db:"author_task_id"`
	AuthorSlot   string `db:"author_slot"`
	UpdatedAt    string `db:"updated_at"`
}

// ListWorkDesignRows are the designs of the given cards, oldest first.
func (s *Store) ListWorkDesignRows(ctx context.Context, taskIDs []string) ([]WorkDesignRow, error) {
	return selectWork[WorkDesignRow](ctx, s, `SELECT id, task_id, title, status, latest_revision, author_task_id, author_slot, updated_at FROM designs WHERE task_id IN (?) ORDER BY created_at, id`, taskIDs)
}

// ListOpenAwayTasksOf are the open handoffs of the given tasks, those still
// being sent too.
func (s *Store) ListOpenAwayTasksOf(ctx context.Context, taskIDs []string) ([]AwayTask, error) {
	return selectWork[AwayTask](ctx, s, awayTaskSelect+` WHERE a.closed_at IS NULL AND a.task_id IN (?) ORDER BY a.created_at, a.rowid`, taskIDs)
}

// WorkDeferredDispatch is a swarm worker whose dispatch was last deferred,
// and that has not started since: Kind is cap_deferred or step_deferred.
type WorkDeferredDispatch struct {
	ParentTaskID string `db:"parent_task_id"`
	SubtaskID    string `db:"subtask_id"`
	Kind         string `db:"kind"`
	Title        string `db:"title"`
	Since        string `db:"since"`
}

// ListWorkDeferredDispatches are those of the given swarms, with when the
// first deferral of the latest kind was recorded.
func (s *Store) ListWorkDeferredDispatches(ctx context.Context, parentIDs []string) ([]WorkDeferredDispatch, error) {
	return selectWork[WorkDeferredDispatch](ctx, s, `SELECT t.parent_task_id, t.id AS subtask_id, e.kind, t.title,
			(SELECT MIN(f.created_at) FROM swarm_events f WHERE f.parent_task_id = t.parent_task_id AND f.subtask_id = t.id AND f.kind = e.kind) AS since
		FROM swarm_subtasks t JOIN swarm_events e ON e.id = (SELECT MAX(x.id) FROM swarm_events x
			WHERE x.parent_task_id = t.parent_task_id AND x.subtask_id = t.id AND x.kind IN ('cap_deferred', 'step_deferred'))
		WHERE t.parent_task_id IN (?) AND t.status = 'queued' ORDER BY t.id`, parentIDs)
}

// ListReadyReviewTours are the ready tours of the given tasks.
func (s *Store) ListReadyReviewTours(ctx context.Context, taskIDs []string) ([]ReviewTour, error) {
	return selectWork[ReviewTour](ctx, s, `SELECT * FROM review_tours WHERE status = 'ready' AND task_id IN (?) ORDER BY created_at, id`, taskIDs)
}

// OldestPRRead is when the open pull request of a work item that was read
// longest ago was ("" when there is none).
func (s *Store) OldestPRRead(ctx context.Context) (string, error) {
	var at sql.NullString
	err := s.db.GetContext(ctx, &at, `SELECT MIN(s.read_at) FROM pr_status s JOIN work_links l
		ON l.kind = '`+WorkLinkPR+`' AND l.thread_id = s.repo || '#' || s.number AND l.task_id IS NOT NULL WHERE s.state = 'open'`)
	return at.String, err
}
