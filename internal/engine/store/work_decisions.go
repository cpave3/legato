package store

import (
	"context"
	"database/sql"
	"time"
)

// What is kept of decisions (LEG-742): the items the operator parked, and the
// lines of the log of states that are of a decision.

// What became of a decision (WorkStateChange.Event).
const (
	WorkDecisionEntered = "entered"
	// WorkDecisionDecided is one that left by the operator's act,
	// WorkDecisionParked by their parking the item; WorkDecisionLeft one that
	// left without, and WorkDecisionUnknown one of which Legato cannot tell.
	WorkDecisionDecided = "decided"
	WorkDecisionParked  = "parked"
	WorkDecisionLeft    = "left"
	WorkDecisionUnknown = "unknown"
)

// WorkParkRow is an item the operator parked.
type WorkParkRow struct {
	TaskID   string `db:"task_id"`
	Reason   string `db:"reason"`
	ParkedBy string `db:"parked_by"`
	ParkedAt string `db:"parked_at"`
	// PRs are its open pull requests then, each at its head, and Decisions
	// the decisions it had, both comma-separated. Complete says everything
	// that was listed was stopped.
	PRs       string `db:"prs"`
	Decisions string `db:"decisions"`
	Complete  bool   `db:"complete"`
}

// ListWorkParks are those of the given tasks.
func (s *Store) ListWorkParks(ctx context.Context, taskIDs []string) ([]WorkParkRow, error) {
	return selectWork[WorkParkRow](ctx, s, `SELECT task_id, reason, parked_by, parked_at, prs, decisions, complete FROM work_parks WHERE task_id IN (?)`, taskIDs)
}

// SetWorkPark keeps that an item is parked, in place of an earlier time.
func (s *Store) SetWorkPark(ctx context.Context, park WorkParkRow) error {
	_, err := s.db.NamedExecContext(ctx, `INSERT INTO work_parks (task_id, reason, parked_by, parked_at, prs, decisions, complete) VALUES (:task_id, :reason, :parked_by, :parked_at, :prs, :decisions, :complete)
		ON CONFLICT (task_id) DO UPDATE SET reason = excluded.reason, parked_by = excluded.parked_by, parked_at = excluded.parked_at,
			prs = excluded.prs, decisions = excluded.decisions, complete = excluded.complete`, park)
	return err
}

// ClearWorkPark keeps an item parked no longer.
func (s *Store) ClearWorkPark(ctx context.Context, taskID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM work_parks WHERE task_id = ?`, taskID)
	return err
}

// ListWorkDecisionLog are the lines of decisions logged since a time, oldest
// first.
func (s *Store) ListWorkDecisionLog(ctx context.Context, since time.Time) ([]WorkStateChange, error) {
	return selectAllWork[WorkStateChange](ctx, s, `SELECT id, task_id, from_state, to_state, reason, cause, at, decision, event, since FROM work_state_log
		WHERE decision <> '' AND at >= ? ORDER BY id`, since.UTC().Format(time.RFC3339))
}

// FirstWorkDecision is when the first decision kept was logged, "" for none.
func (s *Store) FirstWorkDecision(ctx context.Context) (string, error) {
	var at sql.NullString
	err := s.db.GetContext(ctx, &at, `SELECT MIN(at) FROM work_state_log WHERE decision <> ''`)
	return at.String, err
}

// ListWorkDecisionsEntered are the decisions that ever were one, as the log
// has them.
func (s *Store) ListWorkDecisionsEntered(ctx context.Context) ([]string, error) {
	return selectAllWork[string](ctx, s, `SELECT DISTINCT decision FROM work_state_log WHERE event = '`+WorkDecisionEntered+`'`)
}

// WorkOperatorAct is something the operator did about a card's thread, with
// the decision it would have been. Author and Merged are a merge's: who opened
// the pull request, and whether GitHub merged it by itself.
type WorkOperatorAct struct {
	Decision string `db:"decision" json:"decision"`
	TaskID   string `db:"task_id" json:"task_id"`
	Title    string `db:"title" json:"title,omitempty"`
	At       string `db:"at" json:"at"`
	Author   string `db:"author" json:"-"`
	ByItself bool   `db:"by_itself" json:"-"`
}

// ListWorkOperatorActs are the operator's answers, verdicts and merges since
// a time, about a work item, oldest first. One that was answered before it
// was linked is of the card it was posted on. What was done while the card was
// away is its worker's to count.
func (s *Store) ListWorkOperatorActs(ctx context.Context, since time.Time) ([]WorkOperatorAct, error) {
	return selectAllWork[WorkOperatorAct](ctx, s, `SELECT * FROM (
		SELECT CASE a.source WHEN 'agent_question' THEN 'question:' ELSE 'approval:' END || a.id AS decision, w.task_id, a.title, a.decided_at AS at, '' AS author, 0 AS by_itself
		FROM approval_requests a LEFT JOIN work_links l ON l.kind = '`+WorkLinkApproval+`' AND l.thread_id = a.id JOIN work_items w ON w.task_id = COALESCE(l.task_id, a.task_id)
		WHERE a.status IN ('approved', 'denied', 'answered', 'dismissed', 'failed') AND a.decided_by <> '' AND datetime(a.decided_at) >= datetime(?1)
		UNION ALL SELECT 'question:' || o.id, w.task_id, o.title, o.closed_at, '', 0
		FROM operator_items o LEFT JOIN work_links l ON l.kind = '`+WorkLinkOperatorItem+`' AND l.thread_id = o.id JOIN work_items w ON w.task_id = COALESCE(l.task_id, o.attribution_task_id)
		WHERE o.status = 'closed' AND o.kind IN ('question', 'action') AND o.close_reason IN ('`+OperatorItemDone+`', '`+OperatorItemAnswered+`', '`+OperatorItemOperatorTurn+`') AND datetime(o.closed_at) >= datetime(?1)
		UNION ALL SELECT 'plan:' || p.id || CASE WHEN p.latest_revision > 0 THEN '@' || p.latest_revision ELSE '' END, w.task_id, p.title, COALESCE(p.approved_at, p.rejected_at), '', 0
		FROM plans p LEFT JOIN work_links l ON l.kind = '`+WorkLinkPlan+`' AND l.thread_id = p.id JOIN work_items w ON w.task_id = COALESCE(l.task_id, p.task_id)
		WHERE datetime(COALESCE(p.approved_at, p.rejected_at)) >= datetime(?1)
		UNION ALL SELECT 'plan:design:' || d.id || '@' || d.latest_revision, d.task_id, d.title, COALESCE(d.approved_at, d.rejected_at), '', 0
		FROM designs d JOIN work_items w ON w.task_id = d.task_id
		WHERE datetime(COALESCE(d.approved_at, d.rejected_at)) >= datetime(?1)
		UNION ALL SELECT 'merge:' || s.repo || '#' || s.number, l.task_id, COALESCE(json_extract(s.status, '$.title'), ''), json_extract(s.status, '$.merged_at'), COALESCE(json_extract(s.status, '$.author'), ''),
			COALESCE(json_extract(s.status, '$.auto_merge'), 0) OR COALESCE(json_extract(s.status, '$.in_merge_queue'), 0)
		FROM pr_status s JOIN work_links l ON l.kind = '`+WorkLinkPR+`' AND l.thread_id = s.repo || '#' || s.number AND l.task_id IS NOT NULL
		WHERE s.state = 'merged' AND datetime(json_extract(s.status, '$.merged_at')) >= datetime(?1)
		) acts WHERE NOT EXISTS (SELECT 1 FROM away_tasks a WHERE a.task_id = acts.task_id
			AND datetime(a.created_at) <= datetime(acts.at) AND (a.closed_at IS NULL OR datetime(a.closed_at) >= datetime(acts.at)))
		ORDER BY julianday(at), decision`, since.UTC().Format(time.RFC3339))
}
