package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"
)

// The states of a review brief: the collector reading its signals, the
// briefer writing its items, the brief written, the briefer failed, or the
// brief written for heads that moved on before the operator worked through
// it (LEG-729).
const (
	ReviewBriefCollecting = "collecting"
	ReviewBriefBriefing   = "briefing"
	ReviewBriefReady      = "ready"
	ReviewBriefFailed     = "failed"
	ReviewBriefStale      = "stale"
)

// ReviewBrief is one brief of a review loop: what needs the operator after
// the loop approved (migration 168). Revision counts a loop's briefs from
// 1; PreviousID is the brief a later one is compared with.
type ReviewBrief struct {
	ID              string `db:"id" json:"id"`
	LoopID          string `db:"loop_id" json:"loop_id"`
	RunID           string `db:"run_id" json:"run_id,omitempty"`
	AttemptID       string `db:"attempt_id" json:"-"`
	StepPath        string `db:"step_path" json:"-"`
	HostTask        string `db:"host_task" json:"host_task,omitempty"`
	TaskID          string `db:"task_id" json:"task_id,omitempty"`
	Revision        int    `db:"revision" json:"revision"`
	PreviousID      string `db:"previous_id" json:"previous_id,omitempty"`
	State           string `db:"state" json:"state"`
	Heads           string `db:"heads" json:"-"`
	Signals         string `db:"signals" json:"-"`
	NothingNeeded   bool   `db:"nothing_needed" json:"nothing_needed"`
	Reason          string `db:"reason" json:"reason,omitempty"`
	ExecutionID     string `db:"execution_id" json:"-"`
	BrieferSettings string `db:"briefer_settings" json:"-"`
	Deaths          int    `db:"deaths" json:"-"`
	StartedAt       string `db:"started_at" json:"started_at,omitempty"`
	EndedAt         string `db:"ended_at" json:"ended_at,omitempty"`
	CreatedAt       string `db:"created_at" json:"created_at"`
	UpdatedAt       string `db:"updated_at" json:"updated_at"`
	// QueueDoneAt is when the operator completed or removed the loop's
	// review queue entry at this brief (migration 171); "" while queued.
	QueueDoneAt string `db:"queue_done_at" json:"queue_done_at,omitempty"`
	// Bases: {"<pr>": "<sha>"}, the commit each layer's changes are read
	// from, fixed when the brief was written (migration 171).
	Bases string `db:"bases" json:"-"`
}

// ReviewBriefItem is one thing a brief says needs the operator. Source and
// Anchors are JSON, as the service encodes them.
type ReviewBriefItem struct {
	BriefID     string `db:"brief_id"`
	ID          string `db:"id"`
	Seq         int    `db:"seq"`
	Key         string `db:"key"`
	Kind        string `db:"kind"`
	Severity    string `db:"severity"`
	Title       string `db:"title"`
	WhyHuman    string `db:"why_human"`
	CheckText   string `db:"check_text"`
	Source      string `db:"source"`
	Anchors     string `db:"anchors"`
	Change      string `db:"change"`
	Outcome     string `db:"outcome"`
	OutcomeNote string `db:"outcome_note"`
	OutcomeAt   string `db:"outcome_at"`
	OutcomeBy   string `db:"outcome_by"`
	LoopItemID  string `db:"loop_item_id"`
	CreatedAt   string `db:"created_at"`
	// CarriedRevision is the revision of the loop's brief where the
	// operator gave the outcome this item carries over; 0 when the outcome
	// was given in this brief, or there is none (LEG-775).
	CarriedRevision int `db:"carried_revision"`
	// PriorOutcome, PriorOutcomeNote and PriorRevision are the outcome an
	// earlier revision's item had when this one starts open again: context
	// for the operator, never an outcome of this item.
	PriorOutcome     string `db:"prior_outcome"`
	PriorOutcomeNote string `db:"prior_outcome_note"`
	PriorRevision    int    `db:"prior_revision"`
	// Recommendation is what the briefer recommends the operator do, in
	// plain text; "" when it gave none (LEG-778).
	Recommendation string `db:"recommendation"`
}

// ReviewBriefPost is the comment a loop's brief was posted as on one pull
// request.
type ReviewBriefPost struct {
	LoopID    string `db:"loop_id"`
	PR        int    `db:"pr"`
	CommentID int64  `db:"comment_id"`
	Marker    string `db:"marker"`
	BriefID   string `db:"brief_id"`
	PostedAt  string `db:"posted_at"`
}

// ReviewBriefOutcomeCount is how many brief items of a kind got an outcome
// ("" for none yet).
type ReviewBriefOutcomeCount struct {
	Kind    string `db:"kind" json:"kind"`
	Outcome string `db:"outcome" json:"outcome"`
	Count   int    `db:"n" json:"count"`
}

// NewReviewBriefID is a new brief's ID: rb- and 12 hex characters.
func NewReviewBriefID() string { return "rb-" + randomHex(6) }

// NewReviewBriefItemID is a new brief item's ID: bi- and 12 hex characters.
func NewReviewBriefItemID() string { return "bi-" + randomHex(6) }

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprintf("reading random bytes: %v", err))
	}
	return hex.EncodeToString(b)
}

const reviewBriefColumns = `id, loop_id, run_id, attempt_id, step_path, host_task, task_id, revision, previous_id, state, heads, signals,
	nothing_needed, reason, execution_id, briefer_settings, deaths, started_at, ended_at, created_at, updated_at, bases`

const reviewBriefValues = `:id, :loop_id, :run_id, :attempt_id, :step_path, :host_task, :task_id, :revision, :previous_id, :state, :heads, :signals,
	:nothing_needed, :reason, :execution_id, :briefer_settings, :deaths, :started_at, :ended_at, :created_at, :updated_at, :bases`

const reviewBriefItemColumns = `brief_id, id, seq, key, kind, severity, title, why_human, check_text, source, anchors, change,
	outcome, outcome_note, outcome_at, outcome_by, loop_item_id, created_at, carried_revision, prior_outcome, prior_outcome_note, prior_revision,
	recommendation`

const reviewBriefItemValues = `:brief_id, :id, :seq, :key, :kind, :severity, :title, :why_human, :check_text, :source, :anchors, :change,
	:outcome, :outcome_note, :outcome_at, :outcome_by, :loop_item_id, :created_at, :carried_revision, :prior_outcome, :prior_outcome_note, :prior_revision,
	:recommendation`

func getReviewBrief(ctx context.Context, q sqlx.QueryerContext, query string, args ...any) (*ReviewBrief, error) {
	var b ReviewBrief
	err := sqlx.GetContext(ctx, q, &b, query, args...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// InsertReviewBrief writes a new brief of its loop at the next revision,
// with a new ID when it has none, and returns it as written.
func (s *Store) InsertReviewBrief(ctx context.Context, b ReviewBrief) (*ReviewBrief, error) {
	if b.ID == "" {
		b.ID = NewReviewBriefID()
	}
	now := reviewLoopNow()
	if b.CreatedAt == "" {
		b.CreatedAt = now
	}
	b.UpdatedAt = now
	if b.Heads == "" {
		b.Heads = "{}"
	}
	if b.Signals == "" {
		b.Signals = "{}"
	}
	if b.Bases == "" {
		b.Bases = "{}"
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := tx.GetContext(ctx, &b.Revision, `SELECT COALESCE(MAX(revision), 0) + 1 FROM review_briefs WHERE loop_id = ?`, b.LoopID); err != nil {
		return nil, err
	}
	if _, err := sqlx.NamedExecContext(ctx, tx, `INSERT INTO review_briefs (`+reviewBriefColumns+`) VALUES (`+reviewBriefValues+`)`, b); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetReviewBrief(ctx, b.ID)
}

// UpdateReviewBrief changes a brief in one transaction: change gets the
// brief as it stands and writes what it sets. Its identity (ID, loop,
// revision) stays.
func (s *Store) UpdateReviewBrief(ctx context.Context, id string, change func(*ReviewBrief) error) (*ReviewBrief, error) {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	b, err := getReviewBrief(ctx, tx, `SELECT * FROM review_briefs WHERE id = ?`, id)
	if err != nil {
		return nil, err
	}
	loopID, revision := b.LoopID, b.Revision
	if err := change(b); err != nil {
		return nil, err
	}
	b.ID, b.LoopID, b.Revision, b.UpdatedAt = id, loopID, revision, reviewLoopNow()
	if _, err := sqlx.NamedExecContext(ctx, tx, `UPDATE review_briefs SET run_id = :run_id, attempt_id = :attempt_id, step_path = :step_path,
		host_task = :host_task, task_id = :task_id, previous_id = :previous_id, state = :state, heads = :heads, signals = :signals,
		nothing_needed = :nothing_needed, reason = :reason, execution_id = :execution_id, briefer_settings = :briefer_settings,
		deaths = :deaths, started_at = :started_at, ended_at = :ended_at, updated_at = :updated_at WHERE id = :id`, b); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return b, nil
}

// GetReviewBrief returns one brief, ErrNotFound when there is none.
func (s *Store) GetReviewBrief(ctx context.Context, id string) (*ReviewBrief, error) {
	return getReviewBrief(ctx, s.db, `SELECT * FROM review_briefs WHERE id = ?`, id)
}

// LatestReviewBrief returns a loop's newest brief, in any state.
func (s *Store) LatestReviewBrief(ctx context.Context, loopID string) (*ReviewBrief, error) {
	return getReviewBrief(ctx, s.db, `SELECT * FROM review_briefs WHERE loop_id = ? ORDER BY revision DESC LIMIT 1`, loopID)
}

// LatestReviewBriefForTask returns the newest brief about a board task, of
// any of its loops.
func (s *Store) LatestReviewBriefForTask(ctx context.Context, taskID string) (*ReviewBrief, error) {
	if taskID == "" {
		return nil, ErrNotFound
	}
	return getReviewBrief(ctx, s.db, `SELECT * FROM review_briefs WHERE task_id = ? ORDER BY created_at DESC, rowid DESC LIMIT 1`, taskID)
}

// ListReviewBriefs returns a loop's briefs, first revision first.
func (s *Store) ListReviewBriefs(ctx context.Context, loopID string) ([]ReviewBrief, error) {
	var out []ReviewBrief
	err := s.db.SelectContext(ctx, &out, `SELECT * FROM review_briefs WHERE loop_id = ? ORDER BY revision`, loopID)
	return out, err
}

// ReviewBriefForAttempt returns the brief a workflow step's attempt made,
// so the step never makes two.
func (s *Store) ReviewBriefForAttempt(ctx context.Context, runID, attemptID string) (*ReviewBrief, error) {
	return getReviewBrief(ctx, s.db, `SELECT * FROM review_briefs WHERE run_id = ? AND attempt_id = ? ORDER BY revision DESC LIMIT 1`, runID, attemptID)
}

// ReplaceReviewBriefItems writes a brief's items in place of any it had, in
// order (seq from 1), and marks it ready with nothingNeeded, in one
// transaction.
func (s *Store) ReplaceReviewBriefItems(ctx context.Context, briefID string, items []ReviewBriefItem, nothingNeeded bool, at string) error {
	if at == "" {
		at = reviewLoopNow()
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE review_briefs SET state = ?, nothing_needed = ?, ended_at = ?, updated_at = ? WHERE id = ?`,
		ReviewBriefReady, nothingNeeded, at, reviewLoopNow(), briefID)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM review_brief_items WHERE brief_id = ?`, briefID); err != nil {
		return err
	}
	for i, item := range items {
		item.BriefID, item.Seq = briefID, i+1
		if item.ID == "" {
			item.ID = NewReviewBriefItemID()
		}
		if item.Source == "" {
			item.Source = "{}"
		}
		if item.Anchors == "" {
			item.Anchors = "[]"
		}
		if item.Change == "" {
			item.Change = "new"
		}
		if item.CreatedAt == "" {
			item.CreatedAt = at
		}
		if _, err := sqlx.NamedExecContext(ctx, tx, `INSERT INTO review_brief_items (`+reviewBriefItemColumns+`) VALUES (`+reviewBriefItemValues+`)`, item); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ListReviewBriefItems returns a brief's items in order.
func (s *Store) ListReviewBriefItems(ctx context.Context, briefID string) ([]ReviewBriefItem, error) {
	var out []ReviewBriefItem
	err := s.db.SelectContext(ctx, &out, `SELECT * FROM review_brief_items WHERE brief_id = ? ORDER BY seq`, briefID)
	return out, err
}

// SetReviewBriefItemOutcome records what the operator did with an item,
// in place of any outcome it carried over from an earlier revision.
func (s *Store) SetReviewBriefItemOutcome(ctx context.Context, briefID, itemID, outcome, note, by, at string) error {
	result, err := s.db.ExecContext(ctx, `UPDATE review_brief_items SET outcome = ?, outcome_note = ?, outcome_by = ?, outcome_at = ?, carried_revision = 0
		WHERE brief_id = ? AND id = ?`, outcome, note, by, at, briefID, itemID)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetReviewBriefItemLoopItem records the review loop item a flagged brief
// item made.
func (s *Store) SetReviewBriefItemLoopItem(ctx context.Context, briefID, itemID, loopItemID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE review_brief_items SET loop_item_id = ? WHERE brief_id = ? AND id = ?`, loopItemID, briefID, itemID)
	return err
}

// ReviewBriefPost returns the comment a loop's brief was posted as on a
// pull request, ErrNotFound when none was.
func (s *Store) ReviewBriefPost(ctx context.Context, loopID string, pr int) (*ReviewBriefPost, error) {
	var p ReviewBriefPost
	err := s.db.GetContext(ctx, &p, `SELECT * FROM review_brief_posts WHERE loop_id = ? AND pr = ?`, loopID, pr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// SaveReviewBriefPost records the comment a brief was posted as, in place
// of the one before on that pull request.
func (s *Store) SaveReviewBriefPost(ctx context.Context, p ReviewBriefPost) error {
	_, err := s.db.NamedExecContext(ctx, `INSERT INTO review_brief_posts (loop_id, pr, comment_id, marker, brief_id, posted_at)
		VALUES (:loop_id, :pr, :comment_id, :marker, :brief_id, :posted_at)
		ON CONFLICT(loop_id, pr) DO UPDATE SET comment_id = excluded.comment_id, marker = excluded.marker,
			brief_id = excluded.brief_id, posted_at = excluded.posted_at`, p)
	return err
}

// ReviewBriefOutcomeCounts counts the brief items made since (RFC 3339; ""
// for all) by kind and outcome. An item a later brief marks resolved is
// counted once, in the brief that raised it, and so is an outcome carried
// over to a later brief (LEG-775).
func (s *Store) ReviewBriefOutcomeCounts(ctx context.Context, since string) ([]ReviewBriefOutcomeCount, error) {
	var out []ReviewBriefOutcomeCount
	err := s.db.SelectContext(ctx, &out, `SELECT i.kind, i.outcome, COUNT(*) AS n FROM review_brief_items i
		JOIN review_briefs b ON b.id = i.brief_id
		WHERE i.change != 'resolved' AND i.carried_revision = 0 AND b.created_at >= ?
		GROUP BY i.kind, i.outcome ORDER BY i.kind, i.outcome`, since)
	return out, err
}

// BriefingReviewBrief returns the brief whose briefer a host task's
// briefer slot runs: its newest brief still briefing.
func (s *Store) BriefingReviewBrief(ctx context.Context, hostTask string) (*ReviewBrief, error) {
	return getReviewBrief(ctx, s.db, `SELECT * FROM review_briefs WHERE host_task = ? AND state = ? ORDER BY created_at DESC, rowid DESC LIMIT 1`,
		hostTask, ReviewBriefBriefing)
}

// BriefingReviewBriefOnCard returns the brief being written by a briefer
// that runs on card: the newest of a loop whose agents run there
// (ReviewerTask), else the one card hosts (BriefingReviewBrief);
// ErrNotFound when none is.
func (s *Store) BriefingReviewBriefOnCard(ctx context.Context, card string) (*ReviewBrief, error) {
	brief, err := getReviewBrief(ctx, s.db, `SELECT b.* FROM review_briefs b JOIN review_loops l ON l.id = b.loop_id
		WHERE `+reviewerTaskSQL+` = ? AND b.state = ? ORDER BY b.created_at DESC, b.rowid DESC LIMIT 1`, card, ReviewBriefBriefing)
	if errors.Is(err, ErrNotFound) {
		return s.BriefingReviewBrief(ctx, card)
	}
	return brief, err
}

// LatestReviewBriefForPR returns the newest brief of any loop that reviews
// a pull request (the repository named in any case).
func (s *Store) LatestReviewBriefForPR(ctx context.Context, repo string, number int) (*ReviewBrief, error) {
	return getReviewBrief(ctx, s.db, `SELECT b.* FROM review_briefs b
		JOIN review_loops l ON l.id = b.loop_id
		JOIN review_loop_prs p ON p.loop_id = b.loop_id
		WHERE l.repo = ? COLLATE NOCASE AND p.number = ?
		ORDER BY b.created_at DESC, b.rowid DESC LIMIT 1`, repo, number)
}

// ReviewBriefPostsOf returns the comments a loop's briefs were posted as,
// by pull request.
func (s *Store) ReviewBriefPostsOf(ctx context.Context, loopID string) ([]ReviewBriefPost, error) {
	var out []ReviewBriefPost
	err := s.db.SelectContext(ctx, &out, `SELECT * FROM review_brief_posts WHERE loop_id = ? ORDER BY pr`, loopID)
	return out, err
}

// openBriefItem is an item (i) of a brief that the operator has neither
// acknowledged nor flagged; heldBrief a ready brief (b) whose open loop's
// human gate waits on such an item.
const (
	openBriefItem = `i.change <> 'resolved' AND i.outcome NOT IN ('acknowledged', 'flagged')`
	heldBrief     = `EXISTS (SELECT 1 FROM review_loops l WHERE l.id = b.loop_id AND l.state = '` + ReviewLoopOpenState + `' AND l.brief = 1 AND l.human_gate = 'ready')
		AND EXISTS (SELECT 1 FROM review_brief_items i WHERE i.brief_id = b.id AND ` + openBriefItem + `)`
)

// ListQueuedReviewBriefs returns each loop's newest ready brief while the
// operator has not completed or removed its review queue entry, newest
// first. An older revision never stands in for a newer one marked done, or
// stale. A
// brief its loop's human gate waits on stays, marked done or not, so its
// items can be acted on.
func (s *Store) ListQueuedReviewBriefs(ctx context.Context) ([]ReviewBrief, error) {
	var out []ReviewBrief
	err := s.db.SelectContext(ctx, &out, `SELECT b.* FROM review_briefs b
		WHERE b.state = ? AND (b.queue_done_at = '' OR (`+heldBrief+`))
		AND b.revision = (SELECT MAX(x.revision) FROM review_briefs x WHERE x.loop_id = b.loop_id AND x.state IN (?, ?))
		ORDER BY b.ended_at DESC, b.updated_at DESC, b.rowid DESC`, ReviewBriefReady, ReviewBriefReady, ReviewBriefStale)
	return out, err
}

// LatestWrittenReviewBrief returns a loop's newest written brief: ready, or
// stale.
func (s *Store) LatestWrittenReviewBrief(ctx context.Context, loopID string) (*ReviewBrief, error) {
	return getReviewBrief(ctx, s.db, `SELECT * FROM review_briefs WHERE loop_id = ? AND state IN (?, ?) ORDER BY revision DESC LIMIT 1`,
		loopID, ReviewBriefReady, ReviewBriefStale)
}

// CompleteReviewBrief takes a loop's entry out of the review queue at its
// newest ready brief; acknowledge first acknowledges, in the same
// transaction, each item the operator has neither acknowledged nor flagged.
// ErrNotFound when briefID is not that brief.
func (s *Store) CompleteReviewBrief(ctx context.Context, loopID, briefID, at string, acknowledge bool) error {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE review_briefs SET queue_done_at = ? WHERE loop_id = ? AND state = ?
		AND ? = (SELECT id FROM review_briefs WHERE loop_id = ? AND state = ? ORDER BY revision DESC LIMIT 1)`,
		at, loopID, ReviewBriefReady, briefID, loopID, ReviewBriefReady)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if acknowledge {
		if _, err := tx.ExecContext(ctx, `UPDATE review_brief_items AS i SET outcome = 'acknowledged', outcome_by = 'operator', outcome_at = ?
			WHERE i.brief_id = ? AND `+openBriefItem, at, briefID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MarkReviewBriefsQueueDone takes loops' review queue entries out of the
// queue: every ready brief of theirs not yet marked. A loop whose human
// gate waits on its newest ready brief is left. It returns the loops that
// had one.
func (s *Store) MarkReviewBriefsQueueDone(ctx context.Context, loopIDs []string, at string) ([]string, error) {
	if at == "" {
		at = reviewLoopNow()
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var done []string
	seen := map[string]bool{}
	for _, id := range loopIDs {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		held := false
		if err := tx.GetContext(ctx, &held, `SELECT EXISTS (SELECT 1 FROM review_briefs b WHERE b.id =
			(SELECT id FROM review_briefs WHERE loop_id = ? AND state = ? ORDER BY revision DESC LIMIT 1) AND `+heldBrief+`)`, id, ReviewBriefReady); err != nil {
			return nil, err
		}
		if held {
			continue
		}
		result, err := tx.ExecContext(ctx, `UPDATE review_briefs SET queue_done_at = ? WHERE loop_id = ? AND state = ? AND queue_done_at = ''`,
			at, id, ReviewBriefReady)
		if err != nil {
			return nil, err
		}
		if n, _ := result.RowsAffected(); n > 0 {
			done = append(done, id)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return done, nil
}

// RestoreReviewBriefsQueue puts loops' review queue entries back: the
// queue-done mark of each loop's newest written brief, when it is ready and
// marked, is cleared (the undo of CompleteReviewBrief and
// MarkReviewBriefsQueueDone). Outcomes are left as they are. It returns the
// loops it restored.
func (s *Store) RestoreReviewBriefsQueue(ctx context.Context, loopIDs []string) ([]string, error) {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var restored []string
	seen := map[string]bool{}
	for _, id := range loopIDs {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		result, err := tx.ExecContext(ctx, `UPDATE review_briefs SET queue_done_at = '' WHERE state = ? AND queue_done_at <> ''
			AND id = (SELECT id FROM review_briefs WHERE loop_id = ? AND state IN (?, ?) ORDER BY revision DESC LIMIT 1)`,
			ReviewBriefReady, id, ReviewBriefReady, ReviewBriefStale)
		if err != nil {
			return nil, err
		}
		if n, _ := result.RowsAffected(); n > 0 {
			restored = append(restored, id)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return restored, nil
}

// ReviewBriefItemByID returns a brief item by its ID, of any brief.
func (s *Store) ReviewBriefItemByID(ctx context.Context, itemID string) (*ReviewBriefItem, error) {
	var item ReviewBriefItem
	err := s.db.GetContext(ctx, &item, `SELECT * FROM review_brief_items WHERE id = ? ORDER BY created_at DESC LIMIT 1`, itemID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &item, nil
}

// ReviewBriefMessage is a question the operator asked about a brief item,
// or the author's answer (migration 171), kept with the loop and the
// item's key so it carries across the loop's revisions.
type ReviewBriefMessage struct {
	ID          int     `db:"id"`
	LoopID      string  `db:"loop_id"`
	BriefID     string  `db:"brief_id"`
	ItemID      string  `db:"item_id"`
	ItemKey     string  `db:"item_key"`
	TaskID      string  `db:"task_id"`
	Kind        string  `db:"kind"`
	Author      string  `db:"author"`
	Body        string  `db:"body"`
	DeliveredAt *string `db:"delivered_at"`
	CreatedAt   string  `db:"created_at"`
}

// InsertReviewBriefMessage writes a brief question or answer and returns it.
func (s *Store) InsertReviewBriefMessage(ctx context.Context, m ReviewBriefMessage) (*ReviewBriefMessage, error) {
	if m.CreatedAt == "" {
		m.CreatedAt = reviewLoopNow()
	}
	result, err := s.db.NamedExecContext(ctx, `INSERT INTO review_brief_messages (loop_id, brief_id, item_id, item_key, task_id, kind, author, body, delivered_at, created_at)
		VALUES (:loop_id, :brief_id, :item_id, :item_key, :task_id, :kind, :author, :body, :delivered_at, :created_at)`, m)
	if err != nil {
		return nil, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return nil, err
	}
	var out ReviewBriefMessage
	if err := s.db.GetContext(ctx, &out, `SELECT * FROM review_brief_messages WHERE id = ?`, id); err != nil {
		return nil, err
	}
	return &out, nil
}

// ReplaceLatestReviewBriefAnswer writes the answer to the newest question
// about a loop's item (by key), in place of an answer it already had.
// ErrNotFound when the item has no question.
func (s *Store) ReplaceLatestReviewBriefAnswer(ctx context.Context, m ReviewBriefMessage) (*ReviewBriefMessage, error) {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var question ReviewBriefMessage
	if err := tx.GetContext(ctx, &question, `SELECT * FROM review_brief_messages WHERE loop_id = ? AND item_key = ? AND kind = 'question'
		ORDER BY id DESC LIMIT 1`, m.LoopID, m.ItemKey); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("latest review brief question: %w", ErrNotFound)
		}
		return nil, err
	}
	now := reviewLoopNow()
	var answerID int
	err = tx.GetContext(ctx, &answerID, `SELECT id FROM review_brief_messages WHERE loop_id = ? AND item_key = ? AND kind = 'answer' AND id > ?
		ORDER BY id LIMIT 1`, m.LoopID, m.ItemKey, question.ID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		result, err := tx.ExecContext(ctx, `INSERT INTO review_brief_messages (loop_id, brief_id, item_id, item_key, task_id, kind, author, body, delivered_at, created_at)
			VALUES (?, ?, ?, ?, ?, 'answer', ?, ?, ?, ?)`, m.LoopID, question.BriefID, question.ItemID, m.ItemKey, question.TaskID, m.Author, m.Body, now, now)
		if err != nil {
			return nil, err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return nil, err
		}
		answerID = int(id)
	case err != nil:
		return nil, err
	default:
		if _, err := tx.ExecContext(ctx, `UPDATE review_brief_messages SET body = ?, author = ?, created_at = ? WHERE id = ?`, m.Body, m.Author, now, answerID); err != nil {
			return nil, err
		}
	}
	var out ReviewBriefMessage
	if err := tx.GetContext(ctx, &out, `SELECT * FROM review_brief_messages WHERE id = ?`, answerID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListReviewBriefMessages returns a loop's brief questions and answers, in
// the order they were written.
func (s *Store) ListReviewBriefMessages(ctx context.Context, loopID string) ([]ReviewBriefMessage, error) {
	var out []ReviewBriefMessage
	err := s.db.SelectContext(ctx, &out, `SELECT * FROM review_brief_messages WHERE loop_id = ? ORDER BY id`, loopID)
	return out, err
}

// ListReviewTranscriptBriefMessages are the questions and answers about a
// loop's brief items kept in a tour's transcript (review_transcript.brief_item_id),
// from before briefs kept their own (migration 171), as brief messages with
// the item's key, oldest first. Times are RFC 3339, as the brief's own.
func (s *Store) ListReviewTranscriptBriefMessages(ctx context.Context, loopID string) ([]ReviewBriefMessage, error) {
	var out []ReviewBriefMessage
	err := s.db.SelectContext(ctx, &out, `
		SELECT t.id, b.loop_id, i.brief_id, t.brief_item_id AS item_id, i.key AS item_key, t.task_id, t.kind, t.author, t.body,
			t.delivered_at, t.created_at
		FROM review_transcript t
		JOIN review_brief_items i ON i.id = t.brief_item_id
		JOIN review_briefs b ON b.id = i.brief_id
		WHERE b.loop_id = ? AND t.brief_item_id != ''
		ORDER BY t.id`, loopID)
	for i := range out {
		out[i].CreatedAt = sqliteTimeRFC3339(out[i].CreatedAt)
	}
	return out, err
}

// sqliteTimeRFC3339 is SQLite's datetime('now') form as RFC 3339; another
// form is left as it is.
func sqliteTimeRFC3339(at string) string {
	if t, err := time.Parse("2006-01-02 15:04:05", at); err == nil {
		return t.UTC().Format(time.RFC3339)
	}
	return at
}

// MarkReviewBriefMessageDelivered records that a question reached its agent.
func (s *Store) MarkReviewBriefMessageDelivered(ctx context.Context, id int) error {
	_, err := s.db.ExecContext(ctx, `UPDATE review_brief_messages SET delivered_at = COALESCE(delivered_at, ?) WHERE id = ?`, reviewLoopNow(), id)
	return err
}
