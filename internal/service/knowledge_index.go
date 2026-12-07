package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path"
	"path/filepath"
	"syscall"

	"github.com/cpave3/legato/internal/engine/obsidianmd"
	"github.com/cpave3/legato/internal/engine/obsidianvault"
	"github.com/cpave3/legato/internal/engine/store"
)

// knowledgeWriteLock is the file in the data folder every Legato process on
// it locks around a knowledge write; it is never in the vault.
const knowledgeWriteLock = "knowledge-write.lock"

// lockWrites holds this process's write mutex and the data folder's write
// lock, waiting for both.
func (s *KnowledgeService) lockWrites() (func(), error) {
	s.mu.Lock()
	if s.opts.DataDir == "" {
		return s.mu.Unlock, nil
	}
	file, err := os.OpenFile(filepath.Join(s.opts.DataDir, knowledgeWriteLock), os.O_CREATE|os.O_RDWR, 0o600)
	if err == nil {
		if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
			_ = file.Close()
		}
	}
	if err != nil {
		s.mu.Unlock()
		return nil, knowledgeErr(KnowledgeUnavailable, fmt.Sprintf("the knowledge write lock: %v", err))
	}
	return func() {
		_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		_ = file.Close()
		s.mu.Unlock()
	}, nil
}

// indexPage indexes a page Legato has the bytes of: its row, tags, links
// and search row, and the write's row when write is not nil, in one
// transaction that also resolves again the links to its name (LEG-839). A failure is index_failed naming the page and its version,
// whose file stays.
func (s *KnowledgeService) indexPage(ctx context.Context, root knowledgeRoot, file KnowledgeFile, write *store.KnowledgeWrite) error {
	page, err := indexedPage(root.key, file)
	if err == nil {
		page.IndexedAt = s.opts.Now()
		err = s.db.UpsertKnowledgePage(ctx, page, write, root.resolver())
	}
	if err != nil {
		// The cause is the operator's to read; the agent is told only that
		// the write happened, so it never makes it twice.
		log.Printf("knowledge: %s was written but not indexed: %v", file.Path, err)
		return &KnowledgeError{Code: KnowledgeIndexFailed, Message: fmt.Sprintf("the page was written (version %s); do not repeat the write", file.Version), Path: file.Path, Version: file.Version}
	}
	return nil
}

// indexedPage is what the index keeps of a page's bytes.
func indexedPage(rootKey string, file KnowledgeFile) (store.KnowledgePage, error) {
	doc := obsidianmd.Parse(file.Bytes)
	title := trimMD(path.Base(file.Path))
	page := store.KnowledgePage{
		Root:         rootKey,
		Path:         file.Path,
		PathKey:      obsidianvault.Fold(file.Path),
		BaseKey:      obsidianvault.Fold(title),
		Title:        title,
		H1:           doc.H1,
		Aliases:      doc.Aliases,
		Size:         file.Key.Size,
		ModTimeNs:    file.Key.ModTimeNs,
		ChangeTimeNs: file.Key.ChangeTimeNs,
		Inode:        int64(file.Key.Inode), //nolint:gosec // an inode number is kept as SQLite's integer, bit for bit
		ChangeKey:    file.Key.String,
		Version:      file.Version,
		Body:         pageBody(doc, file.Bytes),
		Links:        pageLinks(doc),
	}
	if original := conflictOf(file.Path); original != "" {
		page.ConflictOf = sql.NullString{String: original, Valid: true}
	}
	for _, tag := range doc.Tags {
		page.Tags = append(page.Tags, store.KnowledgeTag{Key: tag.Key, Display: tag.Display})
	}
	for _, heading := range doc.Headings {
		page.Headings = append(page.Headings, heading.Text)
	}
	front, frontErr := frontmatterOf(doc)
	page.FrontmatterError = frontErr
	if front != nil {
		b, err := json.Marshal(front)
		if err != nil {
			return store.KnowledgePage{}, err
		}
		page.Frontmatter = string(b)
	}
	return page, nil
}
