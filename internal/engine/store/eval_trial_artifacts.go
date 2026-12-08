package store

import (
	"context"
	"database/sql"
	"errors"
)

// What is kept of an eval-started trial (LEG-929, spec LEG-905 § Pure
// evals, After the run): the diff against its base, its changed files and
// the knowledge pages it wrote, so a re-score reads what the trial left
// after its world is gone. See docs/ai/evals.md § Cleanup.

// The kinds of a trial's kept files (EvalTrialArtifactFile.Kind).
const (
	EvalArtifactDiff          = "diff"
	EvalArtifactFile          = "file"
	EvalArtifactKnowledgePage = "knowledge_page"
)

// EvalTrialArtifactSet is what is known of a trial's kept artifacts.
type EvalTrialArtifactSet struct {
	TrialID string `db:"trial_id" json:"trial"`
	// Base is the commit the trial's world started at, "" when unknown.
	Base string `db:"base" json:"base,omitempty"`
	// KeptMs is when the artifacts were kept, 0 while they are not.
	KeptMs int64 `db:"kept_ms" json:"kept_ms"`
	// FilesComplete says every changed file was kept.
	FilesComplete bool  `db:"files_complete" json:"files_complete"`
	FilesBytes    int64 `db:"files_bytes" json:"files_bytes"`
	// Reason says why the changes were not read, "" when they were.
	Reason string `db:"reason" json:"reason,omitempty"`
}

// EvalTrialArtifactFile is one kept file of a trial. A changed file that
// was deleted has Status deleted and no content; one past the cap has Kept
// false and no content.
type EvalTrialArtifactFile struct {
	TrialID   string `db:"trial_id" json:"-"`
	Kind      string `db:"kind" json:"kind"`
	Path      string `db:"path" json:"path"`
	Status    string `db:"status" json:"status,omitempty"`
	Kept      bool   `db:"kept" json:"kept"`
	Truncated bool   `db:"truncated" json:"truncated,omitempty"`
	Size      int64  `db:"size" json:"size"`
	Digest    string `db:"digest" json:"digest,omitempty"`
	Content   []byte `db:"content" json:"-"`
}

// RecordEvalTrialBase records the commit a trial's world starts at.
func (s *Store) RecordEvalTrialBase(ctx context.Context, trialID, base string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO eval_trial_artifacts (trial_id, base) VALUES (?, ?)
		ON CONFLICT(trial_id) DO UPDATE SET base = excluded.base`, trialID, base)
	return err
}

// KeepEvalTrialArtifacts keeps a trial's artifacts in one transaction,
// replacing any kept before; the base recorded is kept when set.Base is
// empty.
func (s *Store) KeepEvalTrialArtifacts(ctx context.Context, set EvalTrialArtifactSet, files []EvalTrialArtifactFile) error {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO eval_trial_artifacts (trial_id, base, kept_ms, files_complete, files_bytes, reason)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(trial_id) DO UPDATE SET base = CASE WHEN excluded.base <> '' THEN excluded.base ELSE eval_trial_artifacts.base END,
			kept_ms = excluded.kept_ms, files_complete = excluded.files_complete, files_bytes = excluded.files_bytes, reason = excluded.reason`,
		set.TrialID, set.Base, set.KeptMs, set.FilesComplete, set.FilesBytes, set.Reason); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM eval_trial_artifact_files WHERE trial_id = ?`, set.TrialID); err != nil {
		return err
	}
	for _, f := range files {
		if _, err := tx.ExecContext(ctx, `INSERT INTO eval_trial_artifact_files (trial_id, kind, path, status, kept, truncated, size, digest, content)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, set.TrialID, f.Kind, f.Path, f.Status, f.Kept, f.Truncated, f.Size, f.Digest, f.Content); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// EvalTrialArtifacts is a trial's artifact set, and whether it has one.
func (s *Store) EvalTrialArtifacts(ctx context.Context, trialID string) (EvalTrialArtifactSet, bool, error) {
	var set EvalTrialArtifactSet
	err := s.db.GetContext(ctx, &set, `SELECT trial_id, base, kept_ms, files_complete, files_bytes, reason
		FROM eval_trial_artifacts WHERE trial_id = ?`, trialID)
	if errors.Is(err, sql.ErrNoRows) {
		return EvalTrialArtifactSet{}, false, nil
	}
	return set, err == nil, err
}

// EvalTrialArtifactFiles are a trial's kept files of a kind, by path; every
// kind when kind is "".
func (s *Store) EvalTrialArtifactFiles(ctx context.Context, trialID, kind string) ([]EvalTrialArtifactFile, error) {
	var out []EvalTrialArtifactFile
	err := s.db.SelectContext(ctx, &out, `SELECT trial_id, kind, path, status, kept, truncated, size, digest, content
		FROM eval_trial_artifact_files WHERE trial_id = ? AND (? = '' OR kind = ?) ORDER BY kind, path`, trialID, kind, kind)
	return out, err
}

// KnowledgeWrittenPaths are the pages Legato wrote under a knowledge root,
// once each, by path.
func (s *Store) KnowledgeWrittenPaths(ctx context.Context, root string) ([]string, error) {
	var out []string
	err := s.db.SelectContext(ctx, &out, `SELECT DISTINCT path FROM knowledge_writes WHERE root = ? ORDER BY path`, root)
	return out, err
}

// PlanWithdrawn is a plan an eval trial left, withdrawn when its world was
// torn down (LEG-929): no reader of open plans lists it, and its rows stay
// for the trace.
const PlanWithdrawn = "withdrawn"

// WithdrawTaskPlans withdraws a task's plans that are not completed,
// rejected or withdrawn already, keeping their rows, and returns how many.
func (s *Store) WithdrawTaskPlans(ctx context.Context, taskID string) (int64, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE plans SET status = ?, updated_at = datetime('now')
		WHERE task_id = ? AND status NOT IN ('completed', 'rejected', ?)`, PlanWithdrawn, taskID, PlanWithdrawn)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
