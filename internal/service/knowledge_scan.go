package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/obsidianvault"
	"github.com/cpave3/legato/internal/engine/store"
)

// The rescan (LEG-842): pages Obsidian Sync brings in, or that the
// operator writes in Obsidian, reach the index. A scan diffs the root
// against the rows' change keys and indexes what is new or changed with
// compare-and-set, so it never overwrites a row a write refreshed
// meanwhile. See docs/ai/knowledge.md § The rescan.

// Search's pre-scan: a last scan older than knowledgeScanFresh is scanned
// again first, for at most knowledgePreScanDeadline.
const (
	knowledgeScanFresh       = 10 * time.Second
	knowledgePreScanDeadline = 2 * time.Second
)

// knowledgeSkipsLogged is how many skipped paths a scan's log line names.
const knowledgeSkipsLogged = 5

// conflictedCopy is the name Obsidian Sync gives a conflicted copy:
// "<original name> (Conflicted copy <device> <YYYYMMDDHHMM>).md", in the
// original's folder.
var conflictedCopy = regexp.MustCompile(`^(.+) \(Conflicted copy .+ \d{12}\)\.md$`)

// ScanStats is what one scan did. Pages counts the root's rows after it,
// conflicted copies included; Conflicted counts those copies alone.
type ScanStats struct {
	Root                        string
	New, Changed, Gone, Skipped int
	Pages, Conflicted           int
}

// conflictOf is the original's path, relative to the root, of a
// conflicted copy; "" for any other page.
func conflictOf(pagePath string) string {
	m := conflictedCopy.FindStringSubmatch(path.Base(pagePath))
	if m == nil {
		return ""
	}
	if dir := path.Dir(pagePath); dir != "." {
		return dir + "/" + m[1] + ".md"
	}
	return m[1] + ".md"
}

// Scan brings the index in line with the current root: it drops other
// roots' rows, indexes new and changed pages, removes gone ones, and
// records the scan in knowledge_scans. A root that cannot be read leaves
// every row in place, records why, and is knowledge_unavailable. Any
// process may call it; one scan runs at a time in a process. It checks
// ctx between pages, and a scan cut off keeps what it indexed but records
// no scan.
func (s *KnowledgeService) Scan(ctx context.Context) (ScanStats, error) {
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	return s.scanLocked(ctx)
}

func (s *KnowledgeService) scanLocked(ctx context.Context) (ScanStats, error) {
	cfg, err := s.settings.Effective(ctx)
	if err != nil {
		return ScanStats{}, knowledgeErr(KnowledgeUnavailable, err.Error())
	}
	key := knowledgeRootKey(cfg.Knowledge)
	root, err := s.rootFor(cfg.Knowledge)
	if err != nil {
		return ScanStats{}, s.scanUnavailable(ctx, key, err)
	}
	// A root Legato cannot write is still read: only a missing or
	// unreadable root stops a scan.
	if h := root.driver.Health(); h.State != obsidianvault.StateOK && h.State != obsidianvault.StateNotWritable {
		return ScanStats{}, s.scanUnavailable(ctx, key, &KnowledgeError{Code: KnowledgeUnavailable, Message: h.Detail, state: h.State})
	}
	if err := s.db.DeleteKnowledgePagesOutsideRoot(ctx, root.key); err != nil {
		return ScanStats{}, fmt.Errorf("drop other roots' pages: %w", err)
	}
	rows, err := s.db.KnowledgePageKeys(ctx, root.key)
	if err != nil {
		return ScanStats{}, fmt.Errorf("read the index's keys: %w", err)
	}
	known := make(map[string]string, len(rows))
	byPath := make(map[string]store.KnowledgePageKey, len(rows))
	byKey := make(map[string]store.KnowledgePageKey, len(rows))
	for _, row := range rows {
		known[row.Path] = row.ChangeKey
		byPath[row.Path], byKey[row.PathKey] = row, row
	}
	diff, err := root.driver.Scan(known)
	if err != nil {
		return ScanStats{}, s.scanUnavailable(ctx, key, err)
	}
	s.logSkipped(diff.Skipped)
	stats := ScanStats{Root: root.key, Skipped: len(diff.Skipped)}
	// taken are the folded paths a new or changed page holds now, so a
	// page renamed in case only is not deleted as gone.
	taken := map[string]bool{}
	for i, scanned := range append(append([]KnowledgeScanned{}, diff.New...), diff.Changed...) {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		pathKey := obsidianvault.Fold(scanned.Path)
		taken[pathKey] = true
		wrote, err := s.scanPage(ctx, root, scanned.Path, byKey[pathKey].ChangeKey)
		if err != nil {
			return stats, err
		}
		switch {
		case !wrote:
		case i < len(diff.New):
			stats.New++
		default:
			stats.Changed++
		}
	}
	for _, gone := range diff.Gone {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		row, ok := byPath[gone]
		if !ok || taken[row.PathKey] {
			continue
		}
		deleted, err := s.db.DeleteKnowledgePageIf(ctx, row.ID, row.ChangeKey, root.resolver())
		if err != nil {
			return stats, fmt.Errorf("drop %s from the index: %w", gone, err)
		}
		if deleted {
			stats.Gone++
		}
	}
	rec, err := s.db.RecordKnowledgeScan(ctx, root.key, s.opts.Now())
	if err != nil {
		return stats, fmt.Errorf("record the scan: %w", err)
	}
	stats.Pages, stats.Conflicted = rec.PageCount, rec.Conflicted
	return stats, nil
}

// scanPage reads and indexes one new or changed page over the key its row
// had when the scan began ("" for none). A page that is being written, has
// gone or has grown past the cap since the walk is left for the next pass.
func (s *KnowledgeService) scanPage(ctx context.Context, root knowledgeRoot, pagePath, prevKey string) (bool, error) {
	file, err := root.driver.Read(pagePath)
	var kerr *KnowledgeError
	switch {
	case errors.Is(err, ErrKnowledgeUnstable):
		return false, nil
	// codeeval-ignore lost-errors/error-to-success: a page gone, linked or over the cap since the walk is the next pass's to see.
	case errors.As(err, &kerr) && kerr.Code != KnowledgeUnavailable:
		return false, nil
	case err != nil:
		return false, s.scanUnavailable(ctx, root.key, err)
	}
	wrote, err := s.indexIf(ctx, root, file, prevKey)
	if err != nil {
		return false, fmt.Errorf("index %s: %w", file.Path, err)
	}
	return wrote, nil
}

// indexIf indexes a page Legato did not write, only over the row's key it
// knew ("" for no row yet).
func (s *KnowledgeService) indexIf(ctx context.Context, root knowledgeRoot, file KnowledgeFile, prevKey string) (bool, error) {
	page, err := indexedPage(root.key, file)
	if err != nil {
		return false, err
	}
	page.IndexedAt = s.opts.Now()
	return s.db.UpsertKnowledgePageIf(ctx, page, prevKey, root.resolver())
}

// scanUnavailable records why a root cannot be scanned, when the error
// says it is unavailable and there is a root to record it on, and returns
// the error.
func (s *KnowledgeService) scanUnavailable(ctx context.Context, rootKey string, err error) error {
	var kerr *KnowledgeError
	if rootKey == "" || !errors.As(err, &kerr) || kerr.Code != KnowledgeUnavailable {
		return err
	}
	if markErr := s.db.MarkKnowledgeScanUnavailable(ctx, rootKey, s.opts.Now(), kerr.Message); markErr != nil {
		return fmt.Errorf("%w (and recording it failed: %v)", err, markErr)
	}
	return err
}

// logSkipped logs what a scan passed over, once for each set of paths:
// a file that stays skipped is not logged again.
func (s *KnowledgeService) logSkipped(skipped []KnowledgeSkip) {
	paths := make([]string, len(skipped))
	for i, skip := range skipped {
		paths[i] = skip.Path + " (" + skip.Reason + ")"
	}
	set := strings.Join(paths, "\n")
	if set == s.lastSkipped {
		return
	}
	s.lastSkipped = set
	if len(paths) == 0 {
		return
	}
	named := paths
	if len(named) > knowledgeSkipsLogged {
		named = named[:knowledgeSkipsLogged]
	}
	log.Printf("knowledge: the scan passes over %d paths (links, pages over 1 MiB, unreadable folders): %s", len(paths), strings.Join(named, ", "))
}

// preScan scans before a search when the last scan of the root is older
// than knowledgeScanFresh, for at most knowledgePreScanDeadline. It does
// not wait for a scan already running in this process, and after a scan
// cut off at the deadline it lets searches answer from the index for
// knowledgeScanFresh while the loop catches up. Only knowledge_off and
// knowledge_unavailable are returned; other failures are logged, and the
// search answers from the index.
func (s *KnowledgeService) preScan(ctx context.Context, rootKey string) error {
	now := s.opts.Now()
	s.partialMu.Lock()
	partial := s.lastPartialScanAt
	s.partialMu.Unlock()
	if !partial.IsZero() && now.Sub(partial) <= knowledgeScanFresh {
		return nil
	}
	rec, err := s.db.KnowledgeScanByRoot(ctx, rootKey)
	// codeeval-ignore lost-errors/log-and-continue: a search answers from the index when the scan record cannot be read; the loop scans again within 30 seconds.
	if err != nil {
		log.Printf("knowledge: read the last scan: %v", err)
		return nil
	}
	if rec.LastScanAt != nil && now.Sub(*rec.LastScanAt) <= knowledgeScanFresh {
		return nil
	}
	if !s.scanMu.TryLock() {
		return nil
	}
	defer s.scanMu.Unlock()
	scanCtx, cancel := context.WithTimeout(ctx, s.preScanDeadline)
	defer cancel()
	_, err = s.scanLocked(scanCtx)
	var kerr *KnowledgeError
	switch {
	case err == nil:
	case scanCtx.Err() != nil:
		s.partialMu.Lock()
		s.lastPartialScanAt = now
		s.partialMu.Unlock()
	case errors.As(err, &kerr) && (kerr.Code == KnowledgeUnavailable || kerr.Code == KnowledgeOff):
		return err
	default:
		log.Printf("knowledge: the scan before a search failed: %v", err)
	}
	return nil
}

// readPageKey is the folded path a page asked for by path has in the
// index: with .md, whether or not it was asked with it.
func readPageKey(asked string) string {
	return obsidianvault.Fold(trimMD(asked) + ".md")
}

// refreshRead brings a page's row in line with the file a read found,
// over the row's key from before the read, so a write in between wins. A
// failure is logged; the read still answers.
func (s *KnowledgeService) refreshRead(ctx context.Context, root knowledgeRoot, before store.KnowledgePage, file KnowledgeFile) {
	if before.ChangeKey == file.Key.String && before.ChangeKey != "" {
		return
	}
	if _, err := s.indexIf(ctx, root, file, before.ChangeKey); err != nil {
		log.Printf("knowledge: index %s after reading it: %v", file.Path, err)
	}
}

// forgetRead drops the row of a page a read found gone, over the row's key
// from before the read.
func (s *KnowledgeService) forgetRead(ctx context.Context, root knowledgeRoot, before store.KnowledgePage) {
	if before.ID == 0 {
		return
	}
	if _, err := s.db.DeleteKnowledgePageIf(ctx, before.ID, before.ChangeKey, root.resolver()); err != nil {
		log.Printf("knowledge: drop %s from the index: %v", before.Path, err)
	}
}
