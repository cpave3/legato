package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"
)

// The rescan's store calls (LEG-842): the keys a scan diffs against, the
// compare-and-set delete, the root change, and knowledge_scans.

// KnowledgePageKey is what a scan knows of a row: its id, real path,
// folded path and change key as stored.
type KnowledgePageKey struct {
	ID        int64  `db:"id"`
	Path      string `db:"path"`
	PathKey   string `db:"path_key"`
	ChangeKey string `db:"change_key"`
}

// KnowledgePageKeys lists a root's rows with their change keys.
func (s *Store) KnowledgePageKeys(ctx context.Context, root string) ([]KnowledgePageKey, error) {
	var keys []KnowledgePageKey
	err := s.db.SelectContext(ctx, &keys, `SELECT id, path, path_key, change_key FROM knowledge_pages WHERE root = ? ORDER BY path`, root)
	return keys, err
}

// DeleteKnowledgePageIf deletes a page's row, tags, links and search row,
// but only while its change key is still prevKey, so a row a write has
// just refreshed stays. The links to it are then unresolved, and resolve
// resolves again those of its root that name its base key. It reports
// whether it deleted. Write records are never deleted.
func (s *Store) DeleteKnowledgePageIf(ctx context.Context, id int64, prevKey string, resolve KnowledgeResolver) (bool, error) {
	deleted := false
	err := s.knowledgeTx(ctx, func(tx *sqlx.Tx) error {
		var page struct {
			Root    string `db:"root"`
			BaseKey string `db:"base_key"`
		}
		err := tx.GetContext(ctx, &page, `SELECT root, base_key FROM knowledge_pages WHERE id = ? AND change_key = ?`, id, prevKey)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		deleted = true
		if err := deleteKnowledgePages(ctx, tx, `SELECT ?`, id); err != nil {
			return err
		}
		return resolveKnowledgeLinks(ctx, tx, page.Root, resolve, 0, page.BaseKey)
	})
	return deleted && err == nil, err
}

// DeleteKnowledgePagesOutsideRoot deletes the rows of every root but this
// one, with their tags, links and search rows, and those roots' scan
// records. Write records are never deleted.
func (s *Store) DeleteKnowledgePagesOutsideRoot(ctx context.Context, root string) error {
	return s.knowledgeTx(ctx, func(tx *sqlx.Tx) error {
		if err := deleteKnowledgePages(ctx, tx, `SELECT id FROM knowledge_pages WHERE root <> ?`, root); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM knowledge_scans WHERE root <> ?`, root)
		return err
	})
}

// deleteKnowledgePages deletes the pages whose ids the query (with its one
// argument) selects, with their search rows, tags and links. The search
// table is virtual, so no foreign key reaches it; tags and links are
// deleted here too rather than left to the foreign keys.
func deleteKnowledgePages(ctx context.Context, tx *sqlx.Tx, ids string, arg any) error {
	for _, q := range []string{
		`DELETE FROM knowledge_fts WHERE rowid IN (` + ids + `)`,
		`DELETE FROM knowledge_tags WHERE page_id IN (` + ids + `)`,
		`DELETE FROM knowledge_links WHERE page_id IN (` + ids + `)`,
		`DELETE FROM knowledge_pages WHERE id IN (` + ids + `)`,
	} {
		if _, err := tx.ExecContext(ctx, q, arg); err != nil {
			return err
		}
	}
	return nil
}

// KnowledgeScanRecord is the rescan's record of a root. LastScanAt is nil
// before a scan has completed; UnavailableSince is nil while the root can
// be read.
type KnowledgeScanRecord struct {
	Root             string
	LastScanAt       *time.Time
	PageCount        int
	Conflicted       int
	UnavailableSince *time.Time
	Error            string
}

type knowledgeScanRow struct {
	Root             string         `db:"root"`
	LastScanAt       sql.NullString `db:"last_scan_at"`
	PageCount        sql.NullInt64  `db:"page_count"`
	Conflicted       sql.NullInt64  `db:"conflicted"`
	UnavailableSince sql.NullString `db:"unavailable_since"`
	Error            sql.NullString `db:"error"`
}

// KnowledgeScanByRoot reads a root's scan record; a root never scanned
// gives a record with only Root set.
func (s *Store) KnowledgeScanByRoot(ctx context.Context, root string) (KnowledgeScanRecord, error) {
	return knowledgeScanByRoot(ctx, s.db, root)
}

func knowledgeScanByRoot(ctx context.Context, q sqlx.QueryerContext, root string) (KnowledgeScanRecord, error) {
	var row knowledgeScanRow
	err := sqlx.GetContext(ctx, q, &row, `SELECT * FROM knowledge_scans WHERE root = ?`, root)
	if errors.Is(err, sql.ErrNoRows) {
		return KnowledgeScanRecord{Root: root}, nil
	}
	if err != nil {
		return KnowledgeScanRecord{}, err
	}
	rec := KnowledgeScanRecord{Root: root, PageCount: int(row.PageCount.Int64), Conflicted: int(row.Conflicted.Int64), Error: row.Error.String}
	if rec.LastScanAt, err = parseKnowledgeStamp(row.LastScanAt); err != nil {
		return KnowledgeScanRecord{}, fmt.Errorf("knowledge scan of %s: last_scan_at: %w", root, err)
	}
	if rec.UnavailableSince, err = parseKnowledgeStamp(row.UnavailableSince); err != nil {
		return KnowledgeScanRecord{}, fmt.Errorf("knowledge scan of %s: unavailable_since: %w", root, err)
	}
	return rec, nil
}

func parseKnowledgeStamp(s sql.NullString) (*time.Time, error) {
	if !s.Valid || s.String == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339Nano, s.String)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// knowledgeScanStamp keeps sub-second precision: a scan's freshness is
// measured in seconds.
func knowledgeScanStamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// RecordKnowledgeScan records a completed scan of a root at a time: its
// page count and conflicted copies, counted from the rows, with
// unavailable_since and error cleared. It returns the record written.
func (s *Store) RecordKnowledgeScan(ctx context.Context, root string, at time.Time) (KnowledgeScanRecord, error) {
	var rec KnowledgeScanRecord
	err := s.knowledgeTx(ctx, func(tx *sqlx.Tx) error {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO knowledge_scans (root, last_scan_at, page_count, conflicted, unavailable_since, error)
			SELECT ?, ?, COUNT(*), COUNT(conflict_of), NULL, NULL FROM knowledge_pages WHERE root = ?
			ON CONFLICT (root) DO UPDATE SET
				last_scan_at = excluded.last_scan_at, page_count = excluded.page_count,
				conflicted = excluded.conflicted, unavailable_since = NULL, error = NULL`,
			root, knowledgeScanStamp(at), root); err != nil {
			return err
		}
		var err error
		rec, err = knowledgeScanByRoot(ctx, tx, root)
		return err
	})
	return rec, err
}

// MarkKnowledgeScanUnavailable records that a root cannot be read: since
// when (kept from the first failure) and why. Its pages are left alone.
func (s *Store) MarkKnowledgeScanUnavailable(ctx context.Context, root string, at time.Time, reason string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO knowledge_scans (root, unavailable_since, error) VALUES (?, ?, ?)
		ON CONFLICT (root) DO UPDATE SET
			unavailable_since = COALESCE(knowledge_scans.unavailable_since, excluded.unavailable_since),
			error = excluded.error`,
		root, knowledgeScanStamp(at), reason)
	return err
}
