package obsidianvault

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Reasons a Skip gives.
const (
	SkipSymlink    = "symlink"
	SkipTooLarge   = "too_large"
	SkipUnreadable = "unreadable"
)

// File is a page a scan found, by its real path.
type File struct {
	Path string
	Key  ChangeKey
}

// Skip is something a scan passed over that a caller may want to log.
type Skip struct {
	Path   string
	Reason string
}

// ScanResult is how the root differs from what the caller knew. Every
// list is sorted by path.
type ScanResult struct {
	New     []File
	Changed []File
	// Gone are known pages that are no longer pages: removed, or now
	// skipped (grown past the cap, become a link), so callers drop them.
	Gone    []string
	Skipped []Skip
}

// Scan walks the root and compares each page with known, keyed by real
// path; a page whose key differs in any field is changed. It lists ".md"
// files (in any case) only, and passes over dot-entries, non-regular
// files and every symbolic link (so nothing outside the root is read and
// no link makes a loop). Links named "*.md" and links to folders are
// reported in Skipped, as are pages over MaxBytes and folders it cannot
// read; pages under such a folder are not reported gone. It also removes
// temporary files a crash left over an hour ago. A missing or unreadable
// root is *RootError, never an empty listing.
func (v *Vault) Scan(known map[string]ChangeKey) (ScanResult, error) {
	root, err := v.open(false)
	if err != nil {
		return ScanResult{}, err
	}
	defer root.Close()
	s := scanner{v: v, root: root, rootPath: v.rootPath(), known: known, seen: map[string]bool{}}
	if err := s.walk(nil); err != nil {
		return ScanResult{}, err
	}
	for path := range known {
		if !s.seen[path] && !s.underUnreadable(path) {
			s.res.Gone = append(s.res.Gone, path)
		}
	}
	sort.Slice(s.res.New, func(i, j int) bool { return s.res.New[i].Path < s.res.New[j].Path })
	sort.Slice(s.res.Changed, func(i, j int) bool { return s.res.Changed[i].Path < s.res.Changed[j].Path })
	sort.Strings(s.res.Gone)
	sort.Slice(s.res.Skipped, func(i, j int) bool { return s.res.Skipped[i].Path < s.res.Skipped[j].Path })
	return s.res, nil
}

type scanner struct {
	v          *Vault
	root       *os.Root
	rootPath   string
	known      map[string]ChangeKey
	seen       map[string]bool
	unreadable []string
	res        ScanResult
}

func (s *scanner) walk(dir []string) error {
	entries, err := readDir(s.root, dir)
	switch {
	case err != nil && len(dir) == 0:
		return &RootError{State: StateNotReadable, Detail: err.Error()}
	case errors.Is(err, fs.ErrNotExist):
		return nil // it vanished mid-walk: its pages are gone
	case err != nil:
		path := strings.Join(dir, "/")
		s.res.Skipped = append(s.res.Skipped, Skip{Path: path, Reason: SkipUnreadable})
		s.unreadable = append(s.unreadable, path)
		return nil
	}
	removeStale(s.root, dir, entries)
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		path := joinReal(dir, name)
		switch {
		case e.Type()&fs.ModeSymlink != 0:
			if hasMDExt(name) || s.linksToFolder(path) {
				s.res.Skipped = append(s.res.Skipped, Skip{Path: path, Reason: SkipSymlink})
			}
		case e.IsDir():
			if err := s.walk(append(dir[:len(dir):len(dir)], name)); err != nil {
				return err
			}
		case e.Type().IsRegular() && hasMDExt(name):
			s.page(path)
		}
	}
	return nil
}

// page records one regular .md file.
func (s *scanner) page(path string) {
	info, err := s.root.Lstat(osName(path))
	if errors.Is(err, fs.ErrNotExist) {
		return // removed since the folder was listed
	}
	if err != nil {
		s.res.Skipped = append(s.res.Skipped, Skip{Path: path, Reason: SkipUnreadable})
		s.unreadable = append(s.unreadable, path)
		return
	}
	if !info.Mode().IsRegular() {
		return
	}
	if s.v.checkSize(info.Size()) != nil {
		s.res.Skipped = append(s.res.Skipped, Skip{Path: path, Reason: SkipTooLarge})
		return
	}
	s.seen[path] = true
	key := keyOf(info)
	old, ok := s.known[path]
	switch {
	case !ok:
		s.res.New = append(s.res.New, File{Path: path, Key: key})
	case old != key:
		s.res.Changed = append(s.res.Changed, File{Path: path, Key: key})
	}
}

// linksToFolder says whether a link leads to a folder, wherever it is. It
// only stats the target, never lists or reads it.
func (s *scanner) linksToFolder(path string) bool {
	info, err := os.Stat(filepath.Join(s.rootPath, filepath.FromSlash(path)))
	return err == nil && info.IsDir()
}

// underUnreadable says whether a path is, or is under, something the scan
// could not read, so it may still be there.
func (s *scanner) underUnreadable(path string) bool {
	for _, u := range s.unreadable {
		if path == u || strings.HasPrefix(path, u+"/") {
			return true
		}
	}
	return false
}
