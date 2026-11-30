package store

import (
	"context"
	"slices"
	"strings"
)

// What conditions (LEG-740) are worked out from, in bulk.

// ListWaitingWorkItems are the items that wait for something, but for those
// of archived cards.
func (s *Store) ListWaitingWorkItems(ctx context.Context) ([]WorkItemRow, error) {
	return selectAllWork[WorkItemRow](ctx, s, workItemSelect+` WHERE result_json LIKE '%"conditions":[{%'
		AND EXISTS (SELECT 1 FROM tasks t WHERE t.id = task_id AND t.archived_at IS NULL) ORDER BY task_id`)
}

// WorkTargetCard is a card as a condition's target: found by its ID or its
// ticket's key.
type WorkTargetCard struct {
	ID         string  `db:"id"`
	RemoteID   string  `db:"remote_id"`
	Provider   string  `db:"provider"`
	Column     string  `db:"status"`
	RemoteMeta *string `db:"remote_meta"`
	Archived   bool    `db:"archived"`
}

// ListWorkTargetCards are the cards of the given IDs or ticket keys, upper
// case, archived ones last.
func (s *Store) ListWorkTargetCards(ctx context.Context, keys []string) ([]WorkTargetCard, error) {
	const query = `SELECT id, COALESCE(remote_id, '') AS remote_id, COALESCE(provider, '') AS provider, status, remote_meta, archived_at IS NOT NULL AS archived
		FROM tasks WHERE `
	byKey, err := selectWork[WorkTargetCard](ctx, s, query+`upper(remote_id) IN (?) ORDER BY id`, keys)
	if err != nil {
		return nil, err
	}
	byID, err := selectWork[WorkTargetCard](ctx, s, query+`upper(id) IN (?) ORDER BY id`, keys)
	cards := append(byKey, byID...)
	slices.SortStableFunc(cards, func(a, b WorkTargetCard) int {
		switch {
		case a.Archived == b.Archived:
			return 0
		case b.Archived:
			return -1
		}
		return 1
	})
	return cards, err
}

// WorkBranchRow is a branch a task tracks, with its pull request and the
// base that was recorded with it.
type WorkBranchRow struct {
	TaskID string `db:"task_id"`
	Repo   string `db:"repo"`
	Branch string `db:"branch"`
	Number int    `db:"number"`
	Base   string `db:"base"`
}

// ListWorkBranches are the branches with a pull request that the given
// tasks track.
func (s *Store) ListWorkBranches(ctx context.Context, taskIDs []string) ([]WorkBranchRow, error) {
	return selectWork[WorkBranchRow](ctx, s, `SELECT * FROM (SELECT task_id, lower(repo) AS repo, branch,
			COALESCE(CASE WHEN json_valid(pr) THEN json_extract(pr, '$.pr_number') END, 0) AS number,
			COALESCE(CASE WHEN json_valid(pr) THEN json_extract(pr, '$.base') END, '') AS base
		FROM task_branches WHERE task_id IN (?)) WHERE number > 0`, taskIDs)
}

// WorkCloneStack is a recorded stack of a clone a task works or worked in.
type WorkCloneStack struct {
	TaskID   string `db:"task_id"`
	Repo     string `db:"repo"`
	Branches string `db:"branches"`
}

// ListWorkCloneStacks are the stacks that could be read of the given tasks'
// clones, the one read last last.
func (s *Store) ListWorkCloneStacks(ctx context.Context, taskIDs []string) ([]WorkCloneStack, error) {
	return selectWork[WorkCloneStack](ctx, s, `SELECT t.task_id, lower(c.repo) AS repo, k.branches
		FROM job_clone_tasks t JOIN clone_stacks k ON k.clone_id = t.clone_id JOIN job_clones c ON c.id = k.clone_id
		WHERE t.task_id IN (?) AND k.problem = '' ORDER BY k.read_at, k.clone_id`, taskIDs)
}

// PRBranchKey is how ListOpenPRsOfBranches names a branch of a repository.
func PRBranchKey(repo, branch string) string { return repo + " " + branch }

// ListOpenPRsOfBranches are the kept reads of the open pull requests of the
// given branches (PRBranchKey).
func (s *Store) ListOpenPRsOfBranches(ctx context.Context, keys []string) ([]PRStatusRow, error) {
	return selectWork[PRStatusRow](ctx, s, `SELECT * FROM pr_status WHERE state = 'open' AND repo || ' ' || branch IN (?) ORDER BY repo, number`, keys)
}

// LinkedPR is the kept read of a pull request, and the card it is of.
type LinkedPR struct {
	PRStatusRow
	TaskID string `db:"task_id"`
}

// ListLinkedOpenPRs are the kept reads of the open pull requests of cards
// that are not archived.
func (s *Store) ListLinkedOpenPRs(ctx context.Context) ([]LinkedPR, error) {
	return selectAllWork[LinkedPR](ctx, s, `SELECT s.*, l.task_id FROM pr_status s JOIN work_links l ON l.kind = '`+WorkLinkPR+`' AND l.thread_id = s.repo || '#' || s.number
		JOIN tasks t ON t.id = l.task_id AND t.archived_at IS NULL WHERE s.state = 'open' ORDER BY s.repo, s.number`)
}

// KnowsRepository says whether Legato works in a repository: a task's code
// context, a tracked branch, a review loop or a saved repository names it.
func (s *Store) KnowsRepository(ctx context.Context, repo string) (bool, error) {
	var knows bool
	err := s.db.GetContext(ctx, &knows, `SELECT EXISTS (SELECT 1 FROM task_branches WHERE lower(repo) = ?1) OR EXISTS (SELECT 1 FROM review_loops WHERE lower(repo) = ?1)
		OR EXISTS (SELECT 1 FROM repository_presets WHERE lower(repo) = ?1)
		OR EXISTS (SELECT 1 FROM tasks WHERE CASE WHEN json_valid(code_context) THEN lower(json_extract(code_context, '$.repo')) = ?1 ELSE 0 END)`, strings.ToLower(repo))
	return knows, err
}

// WorkCardsBeside are the cards that may wait for something of the given
// ones without having said so yet: those whose pull requests share a review
// loop of theirs, or are stacked on a pull request of theirs.
func (s *Store) WorkCardsBeside(ctx context.Context, taskIDs []string) ([]string, error) {
	sharing, err := selectWork[string](ctx, s, `SELECT DISTINCT o.task_id FROM work_links l
		JOIN review_loops r ON r.id = l.thread_id AND r.state = 'open' JOIN review_loop_prs p ON p.loop_id = r.id
		JOIN work_links o ON o.kind = '`+WorkLinkPR+`' AND o.thread_id = lower(r.repo) || '#' || p.number AND o.task_id IS NOT NULL
		WHERE l.kind = '`+WorkLinkLoop+`' AND l.task_id IN (?)`, taskIDs)
	if err != nil {
		return nil, err
	}
	stacked, err := selectWork[string](ctx, s, `SELECT DISTINCT o.task_id FROM work_links l
		JOIN pr_status b ON l.thread_id = b.repo || '#' || b.number
		JOIN pr_status u ON u.repo = b.repo AND u.state = 'open' AND b.branch <> '' AND CASE WHEN json_valid(u.status) THEN json_extract(u.status, '$.base_branch') END = b.branch
		JOIN work_links o ON o.kind = '`+WorkLinkPR+`' AND o.thread_id = u.repo || '#' || u.number AND o.task_id IS NOT NULL
		WHERE l.kind = '`+WorkLinkPR+`' AND l.task_id IN (?)`, taskIDs)
	return append(sharing, stacked...), err
}
