package store

import (
	"context"
	"strings"
	"time"
)

// UntiedAsk is a live thread tied to no work that Legato has recorded as
// waiting for someone (Mission Control's untied lane; LEG-747). Kind is the
// thread's (WorkLink…), At what is recorded of it (UntiedAt…).
type UntiedAsk struct {
	Kind     string `db:"kind"`
	ThreadID string `db:"thread_id"`
	At       string `db:"at"`
	Title    string `db:"title"`
	Detail   string `db:"detail"`
	// Page is what its page is named by, where that is not the thread: a
	// loop's run, an agent's task.
	Page string `db:"page"`
	// Mark moves with what it waits for.
	Mark string `db:"mark"`
	// Archived says the card it is tied to is archived, and so no work.
	Archived bool `db:"archived"`
}

// What is recorded of an untied thread.
const (
	// UntiedAtStep is a run at a gate, a manual step or a paused step: Detail
	// names which (WorkflowRun.WaitingAt).
	UntiedAtStep = "step"
	// UntiedRunFailed is a run that failed; it waits for nobody.
	UntiedRunFailed = "failed"
	// UntiedLoopStuck is a review loop that stopped. One whose steward the
	// operator held waits for nobody.
	UntiedLoopStuck = "stuck"
	// UntiedAgentAsks is a running agent at its own prompt, or waiting on the
	// Reeve, with nothing of its own asked of the operator: whether that is
	// the operator's is the reader's to say.
	UntiedAgentAsks = "asks"
	// UntiedPlan is a proposed plan, and UntiedBrief a review brief in the
	// queue with things the operator has not worked through.
	UntiedPlan  = "plan"
	UntiedBrief = "brief"
	// UntiedAway is a handoff that its worker is done with, failed or lost.
	UntiedAway = "away"
)

// untiedAskSelects is one query for each of them, over the threads tied to no
// work (untied).
var untiedAskSelects = []string{
	`SELECT '` + WorkLinkRun + `' AS kind, id AS thread_id, '` + UntiedAtStep + `' AS at, workflow_title AS title, waiting_at AS detail, '' AS page,
			waiting_at || ':' || current_step_id AS mark
		FROM run WHERE waiting_at <> ''`,
	`SELECT '` + WorkLinkRun + `', id, '` + UntiedRunFailed + `', workflow_title, error, '', 'failed:' || current_step_id || ':' || ended_at
		FROM run WHERE status = 'failed'`,
	`SELECT '` + WorkLinkLoop + `', l.id, '` + UntiedLoopStuck + `', l.repo, l.reason, l.run_id, l.phase || ':' || l.pass || ':' || l.reason
		FROM review_loops l JOIN untied u ON u.kind = '` + WorkLinkLoop + `' AND u.thread_id = l.id
		WHERE l.state = '` + ReviewLoopOpenState + `' AND l.phase = 'stuck'`,
	`SELECT '` + WorkLinkAgent + `', e.id, '` + UntiedAgentAsks + `', COALESCE(NULLIF(e.label, ''), NULLIF(t.title, ''), e.task_title), '', a.task_id, 'asks:' || a.activity_at
		FROM executions e JOIN untied u ON u.kind = '` + WorkLinkAgent + `' AND u.thread_id = e.id
		JOIN agent_sessions a ON a.id = e.agent_session_id LEFT JOIN tasks t ON t.id = e.execution_task_id
		WHERE e.status = 'running' AND COALESCE(t.kind, '') <> '` + TaskKindReeve + `'
		AND NOT EXISTS (SELECT 1 FROM approval_requests p WHERE p.execution_id = e.id AND p.status = '` + ApprovalPending + `')
		AND NOT EXISTS (SELECT 1 FROM operator_items o WHERE o.execution_id = e.id AND o.status = '` + OperatorItemOpen + `' AND o.kind IN ('question', 'action'))
		AND (a.activity = 'waiting' OR EXISTS (SELECT 1 FROM reeve_waits w WHERE w.execution_id = e.id AND w.cleared_at IS NULL))`,
	`SELECT '` + WorkLinkPlan + `', p.id, '` + UntiedPlan + `', p.title, '', '', 'proposed:' || p.latest_revision
		FROM plans p JOIN untied u ON u.kind = '` + WorkLinkPlan + `' AND u.thread_id = p.id AND NOT u.archived WHERE p.status = 'proposed'`,
	`SELECT '` + WorkLinkBrief + `', b.id, '` + UntiedBrief + `', l.repo, '', b.loop_id, 'brief:' || b.revision
		FROM review_briefs b JOIN untied u ON u.kind = '` + WorkLinkBrief + `' AND u.thread_id = b.id AND NOT u.archived JOIN review_loops l ON l.id = b.loop_id
		WHERE b.state = '` + ReviewBriefReady + `' AND (b.queue_done_at = '' OR (` + heldBrief + `))
		AND b.revision = (SELECT MAX(x.revision) FROM review_briefs x WHERE x.loop_id = b.loop_id AND x.state IN ('` + ReviewBriefReady + `', '` + ReviewBriefStale + `'))
		AND EXISTS (SELECT 1 FROM review_brief_items i WHERE i.brief_id = b.id AND ` + openBriefItem + `)`,
	`SELECT '` + WorkLinkHandoff + `', h.handoff_id, '` + UntiedAway + `', COALESCE(t.title, h.task_id), h.ended, h.task_id, h.ended || ':' || COALESCE(h.lost_at, '')
		FROM (SELECT *, CASE WHEN lost_at IS NOT NULL THEN 'lost' WHEN json_valid(last_summary) THEN COALESCE(json_extract(last_summary, '$.state'), '') ELSE '' END AS ended FROM away_tasks) h
		JOIN untied u ON u.kind = '` + WorkLinkHandoff + `' AND u.thread_id = h.handoff_id LEFT JOIN tasks t ON t.id = h.task_id
		WHERE h.closed_at IS NULL AND h.ended IN ('lost', 'done', 'failed')`,
}

// ListUntiedAsks is every thread tied to no work that waits for someone, and
// the runs that failed since, in order of kind and thread. A thread not linked
// yet is not among them. Of an archived card it has what still runs: the plans
// and briefs it left, and the runs that failed, went with it.
func (s *Store) ListUntiedAsks(ctx context.Context, failedSince time.Time) ([]UntiedAsk, error) {
	asks := []UntiedAsk{}
	err := s.db.SelectContext(ctx, &asks, `WITH untied AS MATERIALIZED (SELECT w.kind, w.thread_id, `+workLinkArchived+` AS archived FROM work_links w WHERE `+workLinkUntied+`),
		run AS MATERIALIZED (SELECT id, workflow_title, status, error, current_step_id, COALESCE(completed_at, '') AS ended_at,
				CASE WHEN status = 'failed' THEN '' ELSE `+workflowWaitingAt+` END AS waiting_at
			FROM workflow_runs JOIN untied u ON u.kind = '`+WorkLinkRun+`' AND u.thread_id = workflow_runs.id
			WHERE status IN ('running', 'waiting', 'suspended')
			OR (status = 'failed' AND NOT u.archived AND datetime(COALESCE(completed_at, started_at, created_at)) > datetime(?)))
		SELECT q.*, u.archived FROM (`+strings.Join(untiedAskSelects, " UNION ALL ")+`) q
			JOIN untied u ON u.kind = q.kind AND u.thread_id = q.thread_id ORDER BY q.kind, q.thread_id, q.at`, failedSince.UTC().Format(time.RFC3339))
	return asks, err
}
