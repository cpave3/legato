package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
)

// PRStatusRow is a pull request as Legato last read it from GitHub
// (pr_status). Status is the read, JSON the service owns.
type PRStatusRow struct {
	Repo   string `db:"repo"`
	Number int    `db:"number"`
	Branch string `db:"branch"`
	Head   string `db:"head"`
	State  string `db:"state"`
	Status string `db:"status"`
	// Unsettled says the next read is likely to differ.
	Unsettled bool `db:"unsettled"`
	// ReadAt is when the read began, ChangedAt when one last differed, and
	// StaleAt when the branch was pushed to since ("" when it was not).
	ReadAt    string `db:"read_at"`
	ChangedAt string `db:"changed_at"`
	StaleAt   string `db:"stale_at"`
}

// prStatusTime is how pr_status writes a time: it sorts as text.
const prStatusTime = "2006-01-02T15:04:05.000Z"

// PRStatusTime writes a time as pr_status keeps it.
func PRStatusTime(at time.Time) string { return at.UTC().Format(prStatusTime) }

// prStaleFor is how long a read that still finds the head of before a push
// leaves the row stale: GitHub may not have the push everywhere yet.
const prStaleFor = 2 * time.Minute

// RecordPRStatus keeps a read of a pull request, unless a later one is
// kept, and says whether it differs from the one before.
func (s *Store) RecordPRStatus(ctx context.Context, row PRStatusRow) (bool, error) {
	row.Repo = strings.ToLower(row.Repo)
	changed := false
	err := withTx(ctx, s.db, func(tx *sqlx.Tx) error {
		var before PRStatusRow
		err := tx.GetContext(ctx, &before, `SELECT * FROM pr_status WHERE repo = ? AND number = ?`, row.Repo, row.Number)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		known := err == nil
		if known && before.ReadAt > row.ReadAt {
			return nil
		}
		row.StaleAt, row.ChangedAt = "", row.ReadAt
		if known {
			if stillStale(before, row) {
				row.StaleAt, row.Unsettled = before.StaleAt, true
			}
			changed = before.Status != row.Status || before.StaleAt != row.StaleAt
			if !changed {
				row.ChangedAt = before.ChangedAt
			}
		} else {
			changed = true
		}
		_, err = tx.NamedExecContext(ctx, `INSERT INTO pr_status (repo, number, branch, head, state, status, unsettled, read_at, changed_at, stale_at)
			VALUES (:repo, :number, :branch, :head, :state, :status, :unsettled, :read_at, :changed_at, :stale_at)
			ON CONFLICT (repo, number) DO UPDATE SET branch = excluded.branch, head = excluded.head, state = excluded.state, status = excluded.status,
				unsettled = excluded.unsettled, read_at = excluded.read_at, changed_at = excluded.changed_at, stale_at = excluded.stale_at`, row)
		return err
	})
	return changed, err
}

// stillStale says a read does not settle the push its row waits for: it
// began before the push, or it finds the head of before, soon after.
func stillStale(before, read PRStatusRow) bool {
	if before.StaleAt == "" || read.State != "open" {
		return false
	}
	if read.ReadAt <= before.StaleAt {
		return true
	}
	pushed, err := time.Parse(prStatusTime, before.StaleAt)
	began, err2 := time.Parse(prStatusTime, read.ReadAt)
	return err == nil && err2 == nil && read.Head == before.Head && began.Before(pushed.Add(prStaleFor))
}

// MarkPRStatusStale marks the open pull requests of a branch as pushed to
// at at, and returns their numbers.
func (s *Store) MarkPRStatusStale(ctx context.Context, repo, branch string, at time.Time) ([]int, error) {
	var numbers []int
	err := s.db.SelectContext(ctx, &numbers, `UPDATE pr_status SET stale_at = ?, changed_at = ?, unsettled = 1 WHERE repo = ? AND branch = ? AND state = 'open' RETURNING number`,
		PRStatusTime(at), PRStatusTime(at), strings.ToLower(repo), branch)
	return numbers, err
}

// PRStatuses are the kept reads of a repository's pull requests, by number.
func (s *Store) PRStatuses(ctx context.Context, repo string, numbers []int) (map[int]PRStatusRow, error) {
	out := map[int]PRStatusRow{}
	if len(numbers) == 0 {
		return out, nil
	}
	query, args, err := sqlx.In(`SELECT * FROM pr_status WHERE repo = ? AND number IN (?)`, strings.ToLower(repo), numbers)
	if err != nil {
		return nil, err
	}
	var rows []PRStatusRow
	if err := s.db.SelectContext(ctx, &rows, s.db.Rebind(query), args...); err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.Number] = row
	}
	return out, nil
}

// prUntied says a pull request is a bot's and tied to no work: what
// WorkLinks.Untied may list.
const prUntied = `(CASE WHEN json_valid(s.status) THEN COALESCE(json_extract(s.status, '$.author'), '') LIKE '%[bot]' ELSE 0 END
	AND EXISTS (SELECT 1 FROM work_links w WHERE w.kind = 'pr' AND w.thread_id = s.repo || '#' || s.number AND w.task_id IS NULL))`

// prDue says the read of an open pull request is due again, and prFollowed
// that a task tracks it, or an open review loop, or one approved and waiting
// for its merge, has it. Their variables are prDueArgs and prFollowedSince.
const (
	prDue      = `s.state = 'open' AND (s.read_at < ? OR (s.unsettled = 1 AND (s.read_at < ? OR (s.read_at < ? AND s.changed_at > ?))))`
	prFollowed = `(EXISTS (SELECT 1 FROM task_branches b JOIN tasks t ON t.id = b.task_id WHERE t.archived_at IS NULL
			AND lower(b.repo) = s.repo AND json_extract(b.pr, '$.pr_number') = s.number)
		OR EXISTS (SELECT 1 FROM review_loop_prs p JOIN review_loops l ON l.id = p.loop_id
			WHERE lower(l.repo) = s.repo AND p.number = s.number AND (l.state = 'open' OR (l.outcome = 'approved' AND l.closed_at > ?))))`
)

func prDueArgs(now time.Time, maxAge time.Duration) []any {
	return []any{PRStatusTime(now.Add(-maxAge)), PRStatusTime(now.Add(-5 * time.Minute)), PRStatusTime(now.Add(-50 * time.Second)), PRStatusTime(now.Add(-time.Hour))}
}

func prFollowedSince(now time.Time) string {
	return now.Add(-7 * 24 * time.Hour).UTC().Format(time.RFC3339)
}

// PRStatusesDue are the open pull requests whose read is due again at now:
// those a task tracks, an open review loop has or a loop approved and waiting
// for its merge has, and, after them, a bot's that is tied to no
// work (its card may have gone). Due is an unsettled one a minute after the
// last read for an hour after it changed and five minutes after that, any
// other after maxAge. Oldest first, at most limit.
func (s *Store) PRStatusesDue(ctx context.Context, now time.Time, maxAge time.Duration, limit int) ([]PRStatusRow, error) {
	var rows []PRStatusRow
	err := s.db.SelectContext(ctx, &rows, `SELECT s.* FROM pr_status s WHERE `+prDue+` AND (`+prFollowed+` OR `+prUntied+`)
		ORDER BY `+prUntied+`, s.read_at LIMIT ?`, append(prDueArgs(now, maxAge), prFollowedSince(now), limit)...)
	return rows, err
}

// prOpenElsewhere are the open pull requests a task tracks or an open review
// loop has.
const prOpenElsewhere = `SELECT lower(b.repo) AS repo, json_extract(b.pr, '$.pr_number') AS number FROM task_branches b JOIN tasks t ON t.id = b.task_id
		WHERE t.archived_at IS NULL AND json_extract(b.pr, '$.pr_number') > 0 AND upper(json_extract(b.pr, '$.state')) = 'OPEN'
	UNION SELECT lower(l.repo), p.number FROM review_loop_prs p JOIN review_loops l ON l.id = p.loop_id
		WHERE l.state = 'open' AND p.state IN ('', 'open')`

// PRStatusesMissing are the open pull requests a task tracks or an open
// review loop has that were never read, at most limit.
func (s *Store) PRStatusesMissing(ctx context.Context, limit int) ([]PRStatusRow, error) {
	var rows []PRStatusRow
	err := s.db.SelectContext(ctx, &rows, `SELECT f.repo, f.number FROM (`+prOpenElsewhere+`) f
		WHERE NOT EXISTS (SELECT 1 FROM pr_status s WHERE s.repo = f.repo AND s.number = f.number) ORDER BY f.repo, f.number LIMIT ?`, limit)
	return rows, err
}

// DeclaredPRTargets are the pull requests (owner/name#number) that standing
// conditions alone wait for (LEG-740) and that are due: never read, or open
// and due as PRStatusesDue has it; the one read longest ago first. Nothing
// says they exist.
func (s *Store) DeclaredPRTargets(ctx context.Context, now time.Time, maxAge time.Duration) ([]string, error) {
	var targets []string
	err := s.db.SelectContext(ctx, &targets, `SELECT w.target FROM (SELECT DISTINCT target FROM (`+standingWorkConditions+` AND c.predicate = 'merged')) w
		LEFT JOIN pr_status s ON s.repo || '#' || s.number = w.target
		WHERE (s.repo IS NULL AND NOT EXISTS (SELECT 1 FROM (`+prOpenElsewhere+`) f WHERE f.repo || '#' || f.number = w.target))
			OR (`+prDue+` AND NOT `+prFollowed+`)
		ORDER BY COALESCE(s.read_at, ''), w.target`, append(prDueArgs(now, maxAge), prFollowedSince(now))...)
	return targets, err
}

// PRStatusesWithoutMerge are the merged pull requests of the cards a running
// condition waits for (LEG-740) whose merge commit was not read: a lighter
// read saw them merge. Each is due every five minutes, for a week; at most
// limit.
func (s *Store) PRStatusesWithoutMerge(ctx context.Context, now time.Time, limit int) ([]PRStatusRow, error) {
	var rows []PRStatusRow
	err := s.db.SelectContext(ctx, &rows, `SELECT s.* FROM pr_status s WHERE s.state = 'merged' AND s.read_at < ? AND s.changed_at > ?
		AND COALESCE(CASE WHEN json_valid(s.status) THEN json_extract(s.status, '$.merge_commit') END, '') = ''
		AND EXISTS (SELECT 1 FROM work_links l JOIN (`+standingWorkConditions+` AND c.predicate = 'running') c ON substr(c.target, 1, length(l.task_id) + 1) = l.task_id || '@'
			WHERE l.kind = '`+WorkLinkPR+`' AND l.thread_id = s.repo || '#' || s.number)
		ORDER BY s.read_at LIMIT ?`, PRStatusTime(now.Add(-5*time.Minute)), PRStatusTime(now.Add(-7*24*time.Hour)), limit)
	return rows, err
}

// PullRequestEnded says whether a pull request is known to have merged or
// closed: by its kept status, else by the branch or the review loop that
// tracks it. One nothing is known of has not.
func (s *Store) PullRequestEnded(ctx context.Context, repo string, number int) (bool, error) {
	repo = strings.ToLower(repo)
	var ended bool
	err := s.db.GetContext(ctx, &ended, `SELECT
		EXISTS (SELECT 1 FROM pr_status WHERE repo = ?1 AND number = ?2 AND state IN ('merged', 'closed'))
		OR EXISTS (SELECT 1 FROM task_branches WHERE lower(repo) = ?1 AND json_extract(pr, '$.pr_number') = ?2
			AND upper(json_extract(pr, '$.state')) = 'MERGED')
		OR EXISTS (SELECT 1 FROM review_loop_prs p JOIN review_loops l ON l.id = p.loop_id
			WHERE lower(l.repo) = ?1 AND p.number = ?2 AND p.state = 'merged')
		OR (NOT EXISTS (SELECT 1 FROM pr_status WHERE repo = ?1 AND number = ?2)
			AND EXISTS (SELECT 1 FROM task_branches WHERE lower(repo) = ?1 AND json_extract(pr, '$.pr_number') = ?2
				AND upper(json_extract(pr, '$.state')) = 'CLOSED'))`, repo, number)
	return ended, err
}
