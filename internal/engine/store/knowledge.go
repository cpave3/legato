package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
)

// ErrKnowledgePageNotFound: no page row at that root and path key.
var ErrKnowledgePageNotFound = errors.New("knowledge page not in the index")

// KnowledgeTag is one tag of a page: Key folded, Display as written.
type KnowledgeTag struct {
	Key     string `db:"tag_key"`
	Display string `db:"tag"`
}

// KnowledgePage is one indexed page of the knowledge base (LEG-835). Root
// is the knowledge root's absolute path, links resolved; Path the real path
// under it with .md; PathKey and BaseKey are folded. Tags, Headings and Body
// are what the page's search row holds; Headings and Body are not read back.
type KnowledgePage struct {
	ID               int64          `db:"id"`
	Root             string         `db:"root"`
	Path             string         `db:"path"`
	PathKey          string         `db:"path_key"`
	BaseKey          string         `db:"base_key"`
	Title            string         `db:"title"`
	H1               string         `db:"-"`
	Aliases          []string       `db:"-"`
	Frontmatter      string         `db:"-"` // JSON; "" when there is none
	FrontmatterError string         `db:"-"`
	Size             int64          `db:"size"`
	ModTimeNs        int64          `db:"mtime_ns"`
	ChangeTimeNs     int64          `db:"ctime_ns"`
	Inode            int64          `db:"inode"`
	ChangeKey        string         `db:"change_key"`
	Version          string         `db:"version"`
	ConflictOf       sql.NullString `db:"conflict_of"`
	FirstSeenAt      string         `db:"first_seen_at"`
	ChangedAt        string         `db:"changed_at"`
	IndexedAt        time.Time      `db:"-"`
	Tags             []KnowledgeTag `db:"-"`
	Headings         []string       `db:"-"`
	Body             string         `db:"-"`
}

// KnowledgeWrite is one write Legato made to a page, with who made it.
// Root and Path are filled from the page when empty.
type KnowledgeWrite struct {
	Root, Path            string
	Kind                  string // create, edit, append, replace
	HashBefore, HashAfter string
	InstanceID            string
	TaskID, ExecutionID   string
	AgentTool             string
	RunID, StepID         string
	Repo                  string
	WrittenAt             time.Time
}

// knowledgeStamp is how the knowledge tables keep a time: RFC 3339, UTC.
func knowledgeStamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// UpsertKnowledgePage writes a page's row, its tags and its search row and,
// when write is not nil, the write's row, in one transaction, whatever the
// row held before: Legato's own writes are the freshest. An existing row
// keeps its id and first_seen_at.
func (s *Store) UpsertKnowledgePage(ctx context.Context, page KnowledgePage, write *KnowledgeWrite) error {
	return s.knowledgeTx(ctx, func(tx *sqlx.Tx) error {
		return upsertKnowledgePage(ctx, tx, page, write)
	})
}

// UpsertKnowledgePageIf writes a page as UpsertKnowledgePage does (with no
// write row), but only while its row's change key is still prevKey; an
// empty prevKey means there must be no row yet. It reports whether it wrote.
func (s *Store) UpsertKnowledgePageIf(ctx context.Context, page KnowledgePage, prevKey string) (bool, error) {
	wrote := false
	err := s.knowledgeTx(ctx, func(tx *sqlx.Tx) error {
		var current string
		err := tx.GetContext(ctx, &current, `SELECT change_key FROM knowledge_pages WHERE root = ? AND path_key = ?`, page.Root, page.PathKey)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if prevKey != "" {
				return nil
			}
		case err != nil:
			return err
		case prevKey == "" || current != prevKey:
			return nil
		}
		wrote = true
		return upsertKnowledgePage(ctx, tx, page, nil)
	})
	return wrote && err == nil, err
}

// KnowledgePageByKey reads a page's row and tags by its root and folded path.
func (s *Store) KnowledgePageByKey(ctx context.Context, root, pathKey string) (KnowledgePage, error) {
	var row struct {
		KnowledgePage
		H1               sql.NullString `db:"h1"`
		Aliases          string         `db:"aliases"`
		Frontmatter      sql.NullString `db:"frontmatter"`
		FrontmatterError sql.NullString `db:"frontmatter_error"`
		IndexedAt        string         `db:"indexed_at"`
	}
	err := s.db.GetContext(ctx, &row, `SELECT * FROM knowledge_pages WHERE root = ? AND path_key = ?`, root, pathKey)
	if errors.Is(err, sql.ErrNoRows) {
		return KnowledgePage{}, ErrKnowledgePageNotFound
	}
	if err != nil {
		return KnowledgePage{}, err
	}
	page := row.KnowledgePage
	page.H1, page.Frontmatter, page.FrontmatterError = row.H1.String, row.Frontmatter.String, row.FrontmatterError.String
	if page.IndexedAt, err = time.Parse(time.RFC3339, row.IndexedAt); err != nil {
		return KnowledgePage{}, fmt.Errorf("knowledge page %s: indexed_at: %w", row.Path, err)
	}
	if err := json.Unmarshal([]byte(row.Aliases), &page.Aliases); err != nil {
		return KnowledgePage{}, err
	}
	if err := s.db.SelectContext(ctx, &page.Tags, `SELECT tag_key, tag FROM knowledge_tags WHERE page_id = ? ORDER BY rowid`, page.ID); err != nil {
		return KnowledgePage{}, err
	}
	return page, nil
}

func (s *Store) knowledgeTx(ctx context.Context, fn func(*sqlx.Tx) error) error {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// upsertKnowledgePage writes the page, tags, search row and write row in
// the caller's transaction.
func upsertKnowledgePage(ctx context.Context, tx *sqlx.Tx, page KnowledgePage, write *KnowledgeWrite) error {
	aliases := page.Aliases
	if aliases == nil {
		aliases = []string{}
	}
	aliasJSON, err := json.Marshal(aliases)
	if err != nil {
		return err
	}
	stamp := knowledgeStamp(page.IndexedAt)
	var id int64
	if err := tx.GetContext(ctx, &id, `
		INSERT INTO knowledge_pages (
			root, path, path_key, base_key, title, h1, aliases, frontmatter, frontmatter_error,
			size, mtime_ns, ctime_ns, inode, change_key, version, first_seen_at, changed_at, indexed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (root, path_key) DO UPDATE SET
			path = excluded.path, base_key = excluded.base_key, title = excluded.title, h1 = excluded.h1,
			aliases = excluded.aliases, frontmatter = excluded.frontmatter, frontmatter_error = excluded.frontmatter_error,
			size = excluded.size, mtime_ns = excluded.mtime_ns, ctime_ns = excluded.ctime_ns, inode = excluded.inode,
			change_key = excluded.change_key,
			changed_at = CASE WHEN knowledge_pages.version = excluded.version THEN knowledge_pages.changed_at ELSE excluded.changed_at END,
			version = excluded.version, indexed_at = excluded.indexed_at
		RETURNING id`,
		page.Root, page.Path, page.PathKey, page.BaseKey, page.Title, nullIfEmpty(page.H1), string(aliasJSON),
		nullIfEmpty(page.Frontmatter), nullIfEmpty(page.FrontmatterError),
		page.Size, page.ModTimeNs, page.ChangeTimeNs, page.Inode, page.ChangeKey, page.Version, stamp, stamp, stamp); err != nil {
		return err
	}
	if err := writeKnowledgeTags(ctx, tx, id, page.Tags); err != nil {
		return err
	}
	if err := writeKnowledgeFTS(ctx, tx, id, page, aliases); err != nil {
		return err
	}
	if write == nil {
		return nil
	}
	return insertKnowledgeWrite(ctx, tx, page, *write)
}

func writeKnowledgeTags(ctx context.Context, tx *sqlx.Tx, id int64, tags []KnowledgeTag) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM knowledge_tags WHERE page_id = ?`, id); err != nil {
		return err
	}
	for _, tag := range tags {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO knowledge_tags (page_id, tag_key, tag) VALUES (?, ?, ?)`, id, tag.Key, tag.Display); err != nil {
			return err
		}
	}
	return nil
}

// writeKnowledgeFTS rewrites the page's search row, whose rowid is its id.
// The columns are in the table's order: bm25 weights are positional.
func writeKnowledgeFTS(ctx context.Context, tx *sqlx.Tx, id int64, page KnowledgePage, aliases []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM knowledge_fts WHERE rowid = ?`, id); err != nil {
		return err
	}
	tags := make([]string, 0, len(page.Tags))
	for _, tag := range page.Tags {
		tags = append(tags, tag.Display)
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO knowledge_fts (rowid, title, aliases, tags, headings, path, body) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id, page.Title, strings.Join(aliases, "\n"), strings.Join(tags, "\n"), strings.Join(page.Headings, "\n"), page.Path, page.Body)
	return err
}

func insertKnowledgeWrite(ctx context.Context, tx *sqlx.Tx, page KnowledgePage, w KnowledgeWrite) error {
	if w.Root == "" {
		w.Root = page.Root
	}
	if w.Path == "" {
		w.Path = page.Path
	}
	if w.WrittenAt.IsZero() {
		w.WrittenAt = page.IndexedAt
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO knowledge_writes (root, path, kind, hash_before, hash_after, instance_id, task_id,
			execution_id, agent_tool, run_id, step_id, repo, written_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		w.Root, w.Path, w.Kind, w.HashBefore, w.HashAfter, w.InstanceID, w.TaskID,
		w.ExecutionID, w.AgentTool, w.RunID, w.StepID, w.Repo, knowledgeStamp(w.WrittenAt))
	return err
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
