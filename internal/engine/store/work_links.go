package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/jmoiron/sqlx"
)

// Links (LEG-737): work_links, the one work item each thread of work
// belongs to, and the rows the rules that decide it read. The rules are
// internal/service/work_links.go's alone; nothing here chooses an owner.

// WorkLink is a thread and the task it belongs to; TaskID is "" for one
// tied to no work. Via names the rule that decided.
type WorkLink struct {
	Kind      string `db:"kind"`
	ThreadID  string `db:"thread_id"`
	TaskID    string `db:"task_id"`
	Via       string `db:"via"`
	UpdatedAt string `db:"updated_at"`
}

const workLinkSelect = `SELECT kind, thread_id, COALESCE(task_id, '') AS task_id, via, updated_at FROM work_links`

// ListWorkLinks is every link.
func (s *Store) ListWorkLinks(ctx context.Context) ([]WorkLink, error) {
	var links []WorkLink
	err := s.db.SelectContext(ctx, &links, workLinkSelect+` ORDER BY kind, thread_id`)
	return links, err
}

// ListWorkLinksForTask is every thread that belongs to a task.
func (s *Store) ListWorkLinksForTask(ctx context.Context, taskID string) ([]WorkLink, error) {
	var links []WorkLink
	err := s.db.SelectContext(ctx, &links, workLinkSelect+` WHERE task_id = ? ORDER BY kind, thread_id`, taskID)
	return links, err
}

// ListUntiedWorkLinks is every thread of the given kinds tied to no work.
func (s *Store) ListUntiedWorkLinks(ctx context.Context, kinds ...string) ([]WorkLink, error) {
	var links []WorkLink
	err := s.selectIn(ctx, &links, workLinkSelect+` WHERE task_id IS NULL AND kind IN (?) ORDER BY kind, thread_id`, kinds)
	return links, err
}

// GetWorkLink is one thread's link; ErrNotFound for a thread not linked yet.
func (s *Store) GetWorkLink(ctx context.Context, kind, threadID string) (*WorkLink, error) {
	var link WorkLink
	err := s.db.GetContext(ctx, &link, workLinkSelect+` WHERE kind = ? AND thread_id = ?`, kind, threadID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &link, err
}

// ApplyWorkLinks writes the links that changed and drops those of threads
// that are gone, in one transaction; neither writes nothing. A task deleted
// since it was read leaves its thread tied to no work.
func (s *Store) ApplyWorkLinks(ctx context.Context, changed, gone []WorkLink, at time.Time) error {
	if len(changed) == 0 && len(gone) == 0 {
		return nil
	}
	stamp := at.UTC().Format(time.RFC3339)
	return withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		for _, l := range changed {
			if _, err := tx.ExecContext(ctx, `INSERT INTO work_links (kind, thread_id, task_id, via, updated_at)
				VALUES (?, ?, (SELECT id FROM tasks WHERE id = ?), ?, ?)
				ON CONFLICT (kind, thread_id) DO UPDATE SET task_id = excluded.task_id, via = excluded.via, updated_at = excluded.updated_at`,
				l.Kind, l.ThreadID, l.TaskID, l.Via, stamp); err != nil {
				return err
			}
		}
		for _, l := range gone {
			if _, err := tx.ExecContext(ctx, `DELETE FROM work_links WHERE kind = ? AND thread_id = ?`, l.Kind, l.ThreadID); err != nil {
				return err
			}
		}
		return nil
	})
}

// selectIn runs a query whose one (?) is a list; an empty list matches
// nothing. args follow the list's.
func (s *Store) selectIn(ctx context.Context, dest any, query string, list []string, args ...any) error {
	if len(list) == 0 {
		return nil
	}
	query, all, err := sqlx.In(query, append([]any{list}, args...)...)
	if err != nil {
		return err
	}
	return s.db.SelectContext(ctx, dest, query, all...)
}

// WorkTask is what decides whether a task is a work item: a swarm part
// folds into Parent, a run's own task (OwnRun, the task a run makes for its
// agents) into its run's, a Reeve session's task is none.
type WorkTask struct {
	ID        string `db:"id"`
	Kind      string `db:"kind"`
	Ephemeral bool   `db:"ephemeral"`
	Parent    string `db:"parent"`
	OwnRun    string `db:"own_run"`
}

// A run's own task says so in its description, or sits in the Workflows
// workspace. One the operator made a card of (moved out and rewritten) is a
// card.
const workTaskSelect = `SELECT t.id, t.kind, t.ephemeral, '' AS parent, COALESCE(MAX(r.id), '') AS own_run
	FROM tasks t LEFT JOIN workflow_runs r ON r.task_id = t.id AND (t.description = 'Workflow run ' || r.id
		OR t.workspace_id IN (SELECT w.id FROM workspaces w WHERE w.name = '` + WorkflowWorkspaceName + `'))`

const workPartSelect = `SELECT id, '' AS kind, 0 AS ephemeral, parent_task_id AS parent, '' AS own_run FROM swarm_subtasks`

// ListWorkTasks is every task and swarm part.
func (s *Store) ListWorkTasks(ctx context.Context) ([]WorkTask, error) {
	var tasks, parts []WorkTask
	if err := s.db.SelectContext(ctx, &tasks, workTaskSelect+` GROUP BY t.id`); err != nil {
		return nil, err
	}
	if err := s.db.SelectContext(ctx, &parts, workPartSelect); err != nil {
		return nil, err
	}
	return append(tasks, parts...), nil
}

// GetWorkTask is one task or swarm part; nil when there is none.
func (s *Store) GetWorkTask(ctx context.Context, id string) (*WorkTask, error) {
	for _, query := range []string{workPartSelect + ` WHERE id = ?`, workTaskSelect + ` WHERE t.id = ? GROUP BY t.id`} {
		var task WorkTask
		err := s.db.GetContext(ctx, &task, query, id)
		if err == nil {
			return &task, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	return nil, nil
}

// WorkPartIDs are the swarm parts of a task.
func (s *Store) WorkPartIDs(ctx context.Context, taskID string) ([]string, error) {
	var ids []string
	err := s.db.SelectContext(ctx, &ids, `SELECT id FROM swarm_subtasks WHERE parent_task_id = ?`, taskID)
	return ids, err
}

// WorkRun is what a run names.
type WorkRun struct {
	ID            string `db:"id"`
	Title         string `db:"workflow_title"`
	Status        string `db:"status"`
	TaskID        string `db:"task_id"`
	RelatedTaskID string `db:"related_task_id"`
	ParentRunID   string `db:"parent_run_id"`
	CreatedAt     string `db:"created_at"`
}

const workRunSelect = `SELECT r.id, r.workflow_title, r.status, COALESCE(r.task_id, '') AS task_id, COALESCE(r.related_task_id, '') AS related_task_id,
	COALESCE(r.parent_run_id, '') AS parent_run_id, r.created_at FROM workflow_runs r`

// ListWorkRuns is every run, oldest first.
func (s *Store) ListWorkRuns(ctx context.Context) ([]WorkRun, error) {
	var runs []WorkRun
	err := s.db.SelectContext(ctx, &runs, workRunSelect+` ORDER BY r.created_at, r.rowid`)
	return runs, err
}

// ListWorkRunTrees is every run above and below the given ones, themselves
// included, oldest first.
func (s *Store) ListWorkRunTrees(ctx context.Context, ids []string) ([]WorkRun, error) {
	var runs []WorkRun
	err := s.selectIn(ctx, &runs, `WITH RECURSIVE up(id) AS (
			SELECT id FROM workflow_runs WHERE id IN (?)
			UNION SELECT p.parent_run_id FROM workflow_runs p JOIN up ON p.id = up.id WHERE COALESCE(p.parent_run_id, '') <> ''
		), tree(id) AS (
			SELECT id FROM up UNION SELECT c.id FROM workflow_runs c JOIN tree ON c.parent_run_id = tree.id
		)
		`+workRunSelect+` WHERE r.id IN (SELECT id FROM tree) ORDER BY r.created_at, r.rowid`, ids)
	return runs, err
}

// WorkRunIDsNaming are the runs that name one of the tasks: related to it
// (a task input), its own run, or with a step whose agent worked on it.
func (s *Store) WorkRunIDsNaming(ctx context.Context, taskIDs []string) ([]string, error) {
	var ids []string
	for _, query := range []string{
		`SELECT id FROM workflow_runs WHERE related_task_id IN (?)`,
		`SELECT id FROM workflow_runs WHERE task_id IN (?)`,
		`SELECT DISTINCT run_id FROM workflow_step_attempts WHERE task_id IN (?)`,
		`SELECT DISTINCT a.run_id FROM workflow_step_attempts a JOIN agent_sessions s ON s.id = a.agent_session_id WHERE s.task_id IN (?)`,
		`SELECT DISTINCT a.run_id FROM workflow_step_attempts a JOIN executions e ON e.agent_session_id = a.agent_session_id WHERE e.execution_task_id IN (?)`,
	} {
		var found []string
		if err := s.selectIn(ctx, &found, query, taskIDs); err != nil {
			return nil, err
		}
		ids = append(ids, found...)
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

// WorkRunCard is a task, not the run's own, that a step of a run worked on.
type WorkRunCard struct {
	RunID  string `db:"run_id"`
	TaskID string `db:"task_id"`
}

// The session of a finished step's agent is gone; its execution remembers
// the task.
const workRunCardSelect = `SELECT w.run_id, w.task_id FROM (
		SELECT run_id, task_id, started_at, rowid AS n FROM workflow_step_attempts
		UNION ALL
		SELECT a.run_id, COALESCE(s.task_id, e.execution_task_id, ''), a.started_at, a.rowid FROM workflow_step_attempts a
			LEFT JOIN agent_sessions s ON s.id = a.agent_session_id
			LEFT JOIN executions e ON e.agent_session_id = a.agent_session_id
			WHERE a.agent_session_id IS NOT NULL
	) w JOIN workflow_runs r ON r.id = w.run_id
	WHERE w.task_id <> '' AND w.task_id <> COALESCE(r.task_id, '')`

// ListWorkRunCards are the tasks runs' steps worked on, the newest step's
// first; of every run when runIDs is nil.
func (s *Store) ListWorkRunCards(ctx context.Context, runIDs []string) ([]WorkRunCard, error) {
	const newestFirst = ` ORDER BY w.started_at DESC, w.n DESC`
	var cards []WorkRunCard
	if runIDs == nil {
		err := s.db.SelectContext(ctx, &cards, workRunCardSelect+newestFirst)
		return cards, err
	}
	err := s.selectIn(ctx, &cards, workRunCardSelect+` AND w.run_id IN (?)`+newestFirst, runIDs)
	return cards, err
}

// WorkLoop is what a review loop names.
type WorkLoop struct {
	ID         string `db:"id"`
	RunID      string `db:"run_id"`
	HostTask   string `db:"host_task"`
	AuthorTask string `db:"author_task"`
	LinkedTask string `db:"linked_task"`
	Repo       string `db:"repo"`
	State      string `db:"state"`
	Phase      string `db:"phase"`
	CreatedAt  string `db:"created_at"`
}

const workLoopSelect = `SELECT l.id, l.run_id, l.host_task, l.author_task, l.linked_task, l.repo, l.state, l.phase, l.created_at FROM review_loops l`

// ListWorkLoops is every loop.
func (s *Store) ListWorkLoops(ctx context.Context) ([]WorkLoop, error) {
	var loops []WorkLoop
	err := s.db.SelectContext(ctx, &loops, workLoopSelect)
	return loops, err
}

// ListWorkLoopsByID are the loops of the given IDs.
func (s *Store) ListWorkLoopsByID(ctx context.Context, ids []string) ([]WorkLoop, error) {
	var loops []WorkLoop
	err := s.selectIn(ctx, &loops, workLoopSelect+` WHERE l.id IN (?)`, ids)
	return loops, err
}

// WorkLoopIDsNaming are the loops that name one of the tasks (as author,
// linked or host task, or a layer's author) or belong to one of the runs.
func (s *Store) WorkLoopIDsNaming(ctx context.Context, taskIDs, runIDs []string) ([]string, error) {
	var ids []string
	for _, q := range []struct {
		query string
		list  []string
	}{
		{`SELECT id FROM review_loops WHERE author_task IN (?)`, taskIDs},
		{`SELECT id FROM review_loops WHERE linked_task IN (?)`, taskIDs},
		{`SELECT id FROM review_loops WHERE host_task IN (?)`, taskIDs},
		{`SELECT loop_id FROM review_loop_prs WHERE author_task IN (?)`, taskIDs},
		{`SELECT id FROM review_loops WHERE run_id IN (?)`, runIDs},
	} {
		var found []string
		if err := s.selectIn(ctx, &found, q.query, q.list); err != nil {
			return nil, err
		}
		ids = append(ids, found...)
	}
	return ids, nil
}

// WorkPR is one place a pull request is named: a loop's layer (LoopID, with
// the layer's AuthorTask), a task's tracked branch or single field (TaskID),
// or the cache of where pull requests stand (none of them). Repo is lower
// case. Author and State are that place's word, "" for none; an archived
// task's says who opened it, and owns nothing (Archived).
type WorkPR struct {
	Repo       string `db:"repo"`
	Number     int    `db:"number"`
	Branch     string `db:"branch"`
	Author     string `db:"author"`
	State      string `db:"state"`
	LoopID     string `db:"loop_id"`
	LoopOpen   bool   `db:"loop_open"`
	AuthorTask string `db:"author_task"`
	TaskID     string `db:"task_id"`
	Archived   bool   `db:"archived"`
	// Tracked says a task's tracked branch names it, not its single field.
	Tracked bool `db:"tracked"`
	// Cached says the state is the cache's: GitHub's newest word.
	Cached bool   `db:"cached"`
	Title  string `db:"title"`
}

const workPRSelect = `SELECT * FROM (
		SELECT lower(l.repo) AS repo, p.number, p.branch, p.author, lower(p.state) AS state, p.loop_id, l.state = 'open' AS loop_open,
			p.author_task, '' AS task_id, 0 AS archived, 0 AS tracked, 0 AS cached, p.title
			FROM review_loop_prs p JOIN review_loops l ON l.id = p.loop_id
		UNION ALL
		SELECT lower(b.repo), json_extract(b.pr, '$.pr_number'), b.branch, COALESCE(json_extract(b.pr, '$.author'), ''),
			lower(COALESCE(json_extract(b.pr, '$.state'), '')), '', 0, '', b.task_id, t.archived_at IS NOT NULL, 1, 0, ''
			FROM task_branches b JOIN tasks t ON t.id = b.task_id WHERE CASE WHEN json_valid(b.pr) THEN COALESCE(json_extract(b.pr, '$.pr_number'), 0) ELSE 0 END > 0
		UNION ALL
		SELECT lower(json_extract(t.pr_meta, '$.repo')), json_extract(t.pr_meta, '$.pr_number'), COALESCE(json_extract(t.pr_meta, '$.branch'), ''),
			COALESCE(json_extract(t.pr_meta, '$.author'), ''), lower(COALESCE(json_extract(t.pr_meta, '$.state'), '')), '', 0, '', t.id, t.archived_at IS NOT NULL, 0, 0, ''
			FROM tasks t WHERE CASE WHEN json_valid(t.pr_meta) THEN json_extract(t.pr_meta, '$.pr_number') > 0 AND COALESCE(json_extract(t.pr_meta, '$.repo'), '') <> '' ELSE 0 END
		UNION ALL
		SELECT repo, number, branch, '', state, '', 0, '', '', 0, 0, 1, CASE WHEN json_valid(status) THEN COALESCE(json_extract(status, '$.title'), '') ELSE '' END FROM pr_status
	) w`

// The order names a tie's winner: loops, then tasks, by ID.
const workPROrder = ` ORDER BY w.repo, w.number, w.loop_id DESC, w.task_id`

// ListWorkPRs is every place every pull request is named.
func (s *Store) ListWorkPRs(ctx context.Context) ([]WorkPR, error) {
	var prs []WorkPR
	err := s.db.SelectContext(ctx, &prs, workPRSelect+workPROrder)
	return prs, err
}

// ListWorkPRsByID is every place the given pull requests (owner/name#number,
// lower case) are named.
func (s *Store) ListWorkPRsByID(ctx context.Context, ids []string) ([]WorkPR, error) {
	var prs []WorkPR
	err := s.selectIn(ctx, &prs, workPRSelect+` WHERE w.repo || '#' || w.number IN (?)`+workPROrder, ids)
	return prs, err
}

// WorkPRIDsNaming are the pull requests (owner/name#number, lower case) the
// tasks track or the loops review.
func (s *Store) WorkPRIDsNaming(ctx context.Context, taskIDs, loopIDs []string) ([]string, error) {
	var ids []string
	for _, q := range []struct {
		query string
		list  []string
	}{
		{`SELECT w.repo || '#' || w.number FROM (` + workPRSelect + `) w WHERE w.task_id IN (?)`, taskIDs},
		{`SELECT w.repo || '#' || w.number FROM (` + workPRSelect + `) w WHERE w.loop_id IN (?)`, loopIDs},
	} {
		var found []string
		if err := s.selectIn(ctx, &found, q.query, q.list); err != nil {
			return nil, err
		}
		ids = append(ids, found...)
	}
	return ids, nil
}

// WorkAgent is a running agent, or one interrupted and kept to be resumed.
type WorkAgent struct {
	ExecutionID string `db:"execution_id"`
	// TaskID is the task the execution concerns, ExecutionTaskID the one it
	// runs on, RunID the run whose step started it.
	TaskID          string `db:"task_id"`
	ExecutionTaskID string `db:"execution_task_id"`
	RunID           string `db:"run_id"`
	Status          string `db:"status"`
	Slot            string `db:"slot"`
	Title           string `db:"title"`
	StartedAt       string `db:"started_at"`
}

const workAgentSelect = `SELECT e.id AS execution_id, COALESCE(e.task_id, '') AS task_id, COALESCE(e.execution_task_id, '') AS execution_task_id,
	COALESCE(e.workflow_run_id, '') AS run_id, e.status, COALESCE(a.slot, 'main') AS slot,
	COALESCE(NULLIF(e.label, ''), NULLIF(t.title, ''), e.task_title) AS title, e.started_at
	FROM executions e LEFT JOIN agent_sessions a ON a.id = e.agent_session_id LEFT JOIN tasks t ON t.id = e.execution_task_id`

// ListWorkAgents is every agent that runs, or can be resumed.
func (s *Store) ListWorkAgents(ctx context.Context) ([]WorkAgent, error) {
	var agents []WorkAgent
	err := s.db.SelectContext(ctx, &agents, workAgentSelect+` WHERE e.status = 'running' OR a.status = 'interrupted' ORDER BY e.started_at, e.id`)
	return agents, err
}

// GetWorkAgent is one execution, ended ones too; nil when there is none.
func (s *Store) GetWorkAgent(ctx context.Context, executionID string) (*WorkAgent, error) {
	var agent WorkAgent
	err := s.db.GetContext(ctx, &agent, workAgentSelect+` WHERE e.id = ?`, executionID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &agent, err
}

// WorkRef is a thread that names what it belongs to by columns or by its
// source's key: an open Attention item, a pending approval, an open operator
// item, a brief, a plan, a handoff (either side) or a live clone.
type WorkRef struct {
	Kind string `db:"kind"`
	ID   string `db:"id"`
	// Source is an Attention item's producer, or an approval's source.
	Source      string `db:"source"`
	SourceKey   string `db:"source_key"`
	TaskID      string `db:"task_id"`
	OtherTaskID string `db:"other_task_id"`
	ExecutionID string `db:"execution_id"`
	LoopID      string `db:"loop_id"`
	RunID       string `db:"run_id"`
}

// The kinds of thread.
const (
	WorkLinkRun          = "run"
	WorkLinkLoop         = "loop"
	WorkLinkPR           = "pr"
	WorkLinkAgent        = "agent"
	WorkLinkBrief        = "brief"
	WorkLinkAttention    = "attention"
	WorkLinkApproval     = "approval"
	WorkLinkOperatorItem = "operator_item"
	WorkLinkHandoff      = "handoff"
	WorkLinkClone        = "clone"
	WorkLinkPlan         = "plan"
)

// ListWorkRefs is every such thread.
func (s *Store) ListWorkRefs(ctx context.Context) ([]WorkRef, error) {
	var refs []WorkRef
	err := s.db.SelectContext(ctx, &refs, `
		SELECT 'attention' AS kind, id, producer AS source, source_key, task_id, '' AS other_task_id, '' AS execution_id, '' AS loop_id, '' AS run_id
			FROM attention_items WHERE status = 'open'
		UNION ALL SELECT 'approval', id, source, source_key, task_id, '', execution_id, '', '' FROM approval_requests WHERE status = 'pending'
		UNION ALL SELECT 'operator_item', id, '', '', attribution_task_id, task_id, execution_id, '', '' FROM operator_items WHERE status = 'open'
		UNION ALL SELECT 'brief', id, '', '', task_id, host_task, execution_id, loop_id, run_id FROM review_briefs
		UNION ALL SELECT 'plan', id, '', '', task_id, '', '', '', '' FROM plans
		UNION ALL SELECT 'handoff', main_instance_id || '/' || handoff_id, '', '', task_id, '', '', '', '' FROM handoffs
		UNION ALL SELECT 'handoff', handoff_id, '', '', task_id, '', '', '', '' FROM away_tasks
		UNION ALL SELECT 'clone', CAST(id AS TEXT), '', '', task_id, '', execution_id, '', '' FROM job_clones WHERE removed_at IS NULL`)
	return refs, err
}
