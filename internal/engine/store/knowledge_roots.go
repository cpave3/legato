package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/jmoiron/sqlx"
)

// Knowledge roots (LEG-926): the index keeps several roots apart, the
// operator's vault and each eval trial's own root. knowledge_roots says
// which is which, so a scan of the operator's vault drops the operator's
// old roots and keeps every trial's.

// The kinds of knowledge root.
const (
	KnowledgeRootOperator = "operator"
	KnowledgeRootTrial    = "trial"
)

// ErrKnowledgeRootNotFound: no root recorded at that path.
var ErrKnowledgeRootNotFound = errors.New("knowledge root not found")

// KnowledgeRoot is a root the index knows: its key (an absolute path,
// links resolved), its kind, and the eval trial whose root it is.
type KnowledgeRoot struct {
	Root      string `db:"root"`
	Kind      string `db:"kind"`
	Trial     string `db:"trial_id"`
	CreatedAt string `db:"created_at"`
}

// AddKnowledgeRoot records a root; one already recorded keeps its kind.
func (s *Store) AddKnowledgeRoot(ctx context.Context, root KnowledgeRoot) error {
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO knowledge_roots (root, kind, trial_id, created_at) VALUES (?, ?, ?, ?)`,
		root.Root, root.Kind, root.Trial, knowledgeStamp(time.Now()))
	return err
}

// KnowledgeRootByPath reads a recorded root.
func (s *Store) KnowledgeRootByPath(ctx context.Context, root string) (KnowledgeRoot, error) {
	var r KnowledgeRoot
	err := s.db.GetContext(ctx, &r, `SELECT root, kind, trial_id, created_at FROM knowledge_roots WHERE root = ?`, root)
	if errors.Is(err, sql.ErrNoRows) {
		return KnowledgeRoot{}, ErrKnowledgeRootNotFound
	}
	return r, err
}

// KnowledgeRootsOfTrial lists the roots recorded for an eval trial.
func (s *Store) KnowledgeRootsOfTrial(ctx context.Context, trial string) ([]KnowledgeRoot, error) {
	var roots []KnowledgeRoot
	err := s.db.SelectContext(ctx, &roots, `SELECT root, kind, trial_id, created_at FROM knowledge_roots WHERE kind = ? AND trial_id = ? ORDER BY root`,
		KnowledgeRootTrial, trial)
	return roots, err
}

// DropOtherOperatorRoots is a scan of the operator's root: it records the
// root as the operator's, and deletes the rows and scan records of every
// other root that is not a trial's (an older vault or folder setting),
// with their tags, links and search rows. Write records are never deleted.
func (s *Store) DropOtherOperatorRoots(ctx context.Context, root string) error {
	return s.knowledgeTx(ctx, func(tx *sqlx.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO knowledge_roots (root, kind, created_at) VALUES (?, ?, ?)
			ON CONFLICT (root) DO UPDATE SET kind = excluded.kind, trial_id = ''`,
			root, KnowledgeRootOperator, knowledgeStamp(time.Now())); err != nil {
			return err
		}
		const others = `SELECT id FROM knowledge_pages WHERE root <> ? AND root NOT IN (SELECT root FROM knowledge_roots WHERE kind = 'trial')`
		if err := deleteKnowledgePages(ctx, tx, others, root); err != nil {
			return err
		}
		for _, q := range []string{
			`DELETE FROM knowledge_scans WHERE root <> ? AND root NOT IN (SELECT root FROM knowledge_roots WHERE kind = 'trial')`,
			`DELETE FROM knowledge_roots WHERE root <> ? AND kind = 'operator'`,
		} {
			if _, err := tx.ExecContext(ctx, q, root); err != nil {
				return err
			}
		}
		return nil
	})
}

// RemoveKnowledgeRoot deletes a root's rows (pages with their tags, links
// and search rows), its scan record and its record. Write records are kept.
func (s *Store) RemoveKnowledgeRoot(ctx context.Context, root string) error {
	return s.knowledgeTx(ctx, func(tx *sqlx.Tx) error {
		if err := deleteKnowledgePages(ctx, tx, `SELECT id FROM knowledge_pages WHERE root = ?`, root); err != nil {
			return err
		}
		for _, q := range []string{`DELETE FROM knowledge_scans WHERE root = ?`, `DELETE FROM knowledge_roots WHERE root = ?`} {
			if _, err := tx.ExecContext(ctx, q, root); err != nil {
				return err
			}
		}
		return nil
	})
}
