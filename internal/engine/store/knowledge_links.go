package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jmoiron/sqlx"
)

// A page's links (LEG-839): written with the page in its transaction, and
// resolved there by the caller's rule (KnowledgeResolver), which asks the
// index through a KnowledgeLookup bound to that transaction. When a page
// is written or removed, every link of its root whose base key is the
// page's is resolved again, so a page that comes or goes changes the links
// to it with no write to their pages. See docs/ai/knowledge.md § Links.

// KnowledgeLink is one link of a page as the index keeps it. LinkPath is
// the path as written, without its subpath or an added .md; BaseKey is the
// folded name of the page it names, without .md.
type KnowledgeLink struct {
	Kind     string `db:"kind"`
	Raw      string `db:"raw"`
	LinkPath string `db:"link_path"`
	Subpath  string `db:"subpath"`
	Display  string `db:"display"`
	Line     int    `db:"line"`
	BaseKey  string `db:"base_key"`
}

// KnowledgeCandidate is a page a link may resolve to: its id, its real
// path under the root and its folded path.
type KnowledgeCandidate struct {
	ID      int64  `db:"id"`
	Path    string `db:"path"`
	PathKey string `db:"path_key"`
}

// KnowledgeLookup is what a resolver may ask of the index, inside the
// transaction that writes or removes a page, about one root's pages.
type KnowledgeLookup interface {
	// PageAt is the page at a folded path, and whether there is one.
	PageAt(pathKey string) (KnowledgeCandidate, bool, error)
	// PagesNamed are the pages whose folded name without .md is baseKey.
	PagesNamed(baseKey string) ([]KnowledgeCandidate, error)
}

// KnowledgeResolver gives the id of the page a link of the page at
// sourcePath names, 0 when it names none. nil leaves links unresolved.
type KnowledgeResolver func(lookup KnowledgeLookup, sourcePath string, link KnowledgeLink) (int64, error)

type knowledgeTxLookup struct {
	ctx  context.Context
	tx   *sqlx.Tx
	root string
}

func (l knowledgeTxLookup) PageAt(pathKey string) (KnowledgeCandidate, bool, error) {
	var c KnowledgeCandidate
	err := l.tx.GetContext(l.ctx, &c, `SELECT id, path, path_key FROM knowledge_pages WHERE root = ? AND path_key = ?`, l.root, pathKey)
	if errors.Is(err, sql.ErrNoRows) {
		return KnowledgeCandidate{}, false, nil
	}
	return c, err == nil, err
}

func (l knowledgeTxLookup) PagesNamed(baseKey string) ([]KnowledgeCandidate, error) {
	var cs []KnowledgeCandidate
	err := l.tx.SelectContext(l.ctx, &cs, `SELECT id, path, path_key FROM knowledge_pages WHERE root = ? AND base_key = ? ORDER BY path`, l.root, baseKey)
	return cs, err
}

// writeKnowledgeLinks replaces a page's link rows, in the links' order,
// all unresolved until resolveKnowledgeLinks runs.
func writeKnowledgeLinks(ctx context.Context, tx *sqlx.Tx, id int64, links []KnowledgeLink) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM knowledge_links WHERE page_id = ?`, id); err != nil {
		return err
	}
	for _, l := range links {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO knowledge_links (page_id, kind, raw, link_path, subpath, display, line, base_key)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			id, l.Kind, l.Raw, l.LinkPath, l.Subpath, l.Display, l.Line, l.BaseKey); err != nil {
			return err
		}
	}
	return nil
}

// resolveKnowledgeLinks resolves again, with resolve, the links of a root
// that belong to the page pageID or whose base key is baseKey, writing
// each target that changed.
func resolveKnowledgeLinks(ctx context.Context, tx *sqlx.Tx, root string, resolve KnowledgeResolver, pageID int64, baseKey string) error {
	if resolve == nil {
		return nil
	}
	var rows []struct {
		ID int64 `db:"id"`
		KnowledgeLink
		Target sql.NullInt64 `db:"target_page_id"`
		Source string        `db:"source_path"`
	}
	if err := tx.SelectContext(ctx, &rows, `
		SELECT l.id, l.kind, l.raw, l.link_path, l.subpath, l.display, COALESCE(l.line, 0) AS line, l.base_key,
			l.target_page_id, p.path AS source_path
		FROM knowledge_links l JOIN knowledge_pages p ON p.id = l.page_id
		WHERE p.root = ? AND (l.page_id = ? OR l.base_key = ?)`, root, pageID, baseKey); err != nil {
		return err
	}
	lookup := knowledgeTxLookup{ctx: ctx, tx: tx, root: root}
	for _, row := range rows {
		target, err := resolve(lookup, row.Source, row.KnowledgeLink)
		if err != nil {
			return err
		}
		if target == row.Target.Int64 && (target != 0) == row.Target.Valid {
			continue
		}
		next := sql.NullInt64{Int64: target, Valid: target != 0}
		if _, err := tx.ExecContext(ctx, `UPDATE knowledge_links SET target_page_id = ? WHERE id = ?`, next, row.ID); err != nil {
			return err
		}
	}
	return nil
}

// KnowledgeLinkTo is one of a page's links with the path of the page it
// resolves to, not Valid when unresolved.
type KnowledgeLinkTo struct {
	KnowledgeLink
	TargetPath sql.NullString `db:"target_path"`
}

// KnowledgeBacklink is a link to a page: the linking page's path, the
// link's line and its source text.
type KnowledgeBacklink struct {
	Path string `db:"path"`
	Line int    `db:"line"`
	Raw  string `db:"raw"`
}

// KnowledgePageLinks are a page's links, in line order, and at most a
// limit of the links to it, by the linking page's path then line, with how
// many there are in all.
type KnowledgePageLinks struct {
	Links          []KnowledgeLinkTo
	Backlinks      []KnowledgeBacklink
	BacklinksTotal int
}

// KnowledgeLinksOf reads the links of the page at a root and folded path,
// and up to backlinkLimit links to it. A page not in the index has none.
func (s *Store) KnowledgeLinksOf(ctx context.Context, root, pathKey string, backlinkLimit int) (KnowledgePageLinks, error) {
	out := KnowledgePageLinks{Links: []KnowledgeLinkTo{}, Backlinks: []KnowledgeBacklink{}}
	err := s.knowledgeTx(ctx, func(tx *sqlx.Tx) error {
		page, ok, err := knowledgeTxLookup{ctx: ctx, tx: tx, root: root}.PageAt(pathKey)
		if err != nil || !ok {
			return err
		}
		if err := tx.SelectContext(ctx, &out.Links, `
			SELECT l.kind, l.raw, l.link_path, l.subpath, l.display, COALESCE(l.line, 0) AS line, l.base_key, t.path AS target_path
			FROM knowledge_links l LEFT JOIN knowledge_pages t ON t.id = l.target_page_id
			WHERE l.page_id = ? ORDER BY l.line, l.id`, page.ID); err != nil {
			return err
		}
		if err := tx.GetContext(ctx, &out.BacklinksTotal, `SELECT COUNT(*) FROM knowledge_links WHERE target_page_id = ?`, page.ID); err != nil {
			return err
		}
		return tx.SelectContext(ctx, &out.Backlinks, `
			SELECT p.path, COALESCE(l.line, 0) AS line, l.raw
			FROM knowledge_links l JOIN knowledge_pages p ON p.id = l.page_id
			WHERE l.target_page_id = ? ORDER BY p.path, l.line, l.id LIMIT ?`, page.ID, backlinkLimit)
	})
	return out, err
}
