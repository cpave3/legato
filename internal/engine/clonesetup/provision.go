package clonesetup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

// ErrNoPrimary is a setup with files to copy or link, and no main checkout
// to take them from.
var ErrNoPrimary = errors.New("no main checkout of the repository is set")

// maxFiles is the most files one Provision copies and links: a pattern that
// matches more is a mistake (a node_modules, say).
const maxFiles = 2000

// Skip is a file, or a pattern, that was not given to the clone.
type Skip struct {
	Name string `json:"name"`
	Why  string `json:"why"`
}

// Report says what Provision did. Every name is a path in the repository;
// nothing of what a file holds is ever in it.
type Report struct {
	Copied []string `json:"copied,omitempty"`
	Linked []string `json:"linked,omitempty"`
	// Kept are files the clone had already, left as they were.
	Kept []string `json:"kept,omitempty"`
	// Skipped are what it did not give the clone, and why.
	Skipped []Skip `json:"skipped,omitempty"`
}

// Provision copies and links the setup's files from the repository's main
// checkout (primary) into the clone, as Yggdrasil does for a new worktree.
//
// The files are often credentials, and the clone may be an agent's, who can
// change anything in it. So: a path that is not inside the repository is an
// error, before anything is copied. Both folders are opened as roots, so
// nothing outside either is read or written, whatever links they hold. Only
// a file the clone's own .gitignore files ignore is given, so none is ever
// part of the work. A copy has mode 0600, and a file the clone has already
// is left alone. No git runs in the clone's own repository.
func Provision(ctx context.Context, s Setup, primary, clone string) (Report, error) {
	var r Report
	if len(s.Copy) == 0 && len(s.Link) == 0 {
		return r, nil
	}
	if _, err := checked(s); err != nil {
		return r, err
	}
	if primary == "" {
		return r, ErrNoPrimary
	}
	from, err := os.OpenRoot(primary)
	if err != nil {
		return r, fmt.Errorf("opening the main checkout %s: %w", primary, err)
	}
	defer from.Close()
	to, err := os.OpenRoot(clone)
	if err != nil {
		return r, fmt.Errorf("opening the clone %s: %w", clone, err)
	}
	defer to.Close()
	ignore, err := newIgnoreCheck(ctx, to, clone)
	if err != nil {
		return r, err
	}
	defer ignore.Close()

	p := &provisioning{from: from, to: to, primary: primary, ignore: ignore, report: &r, done: map[string]bool{}}
	for _, pattern := range s.Copy {
		p.each(ctx, pattern, true, p.copy)
	}
	for _, pattern := range s.Link {
		p.each(ctx, pattern, false, p.link)
	}
	return r, ctx.Err()
}

type provisioning struct {
	from, to *os.Root
	primary  string
	ignore   *ignoreCheck
	report   *Report
	done     map[string]bool
}

func (p *provisioning) skip(name, why string) {
	p.report.Skipped = append(p.report.Skipped, Skip{Name: name, Why: why})
}

// each gives the clone every file a pattern matches. A folder is its files
// when they are copied, and itself when it is linked to.
func (p *provisioning) each(ctx context.Context, pattern string, files bool, give func(name string) error) {
	pattern, given := path.Clean(filepath.ToSlash(pattern)), pattern
	if files {
		// A folder linked before: its files are copied into one.
		for _, name := range matchOrNone(p.from, pattern) {
			p.dropOwnLink(name)
		}
	}
	names, err := expand(p.from, pattern, files)
	if err != nil {
		p.skip(given, err.Error())
	} else if len(names) == 0 {
		p.skip(given, "not in the main checkout")
	}
	for _, name := range names {
		if len(p.done) >= maxFiles {
			p.skip(given, fmt.Sprintf("more than %d files: the rest were left out", maxFiles))
			return
		}
		if !p.done[name] && ctx.Err() == nil {
			if files {
				p.dropOwnLink(name)
			}
			p.one(ctx, name, give)
		}
	}
}

// dropOwnLink removes a link Legato made to the main checkout's own file, so
// that the file can be copied: the link leads nowhere in a sandbox that does
// not show it.
func (p *provisioning) dropOwnLink(name string) {
	if target, err := p.to.Readlink(name); err == nil && target == p.target(name) {
		_ = p.to.Remove(name)
	}
}

// target is a file of the main checkout, as a link names it.
func (p *provisioning) target(name string) string {
	return filepath.Join(p.primary, filepath.FromSlash(name))
}

// one gives the clone a file it lacks and its git ignores.
func (p *provisioning) one(ctx context.Context, name string, give func(name string) error) {
	if _, err := p.to.Lstat(name); err == nil {
		p.report.Kept = append(p.report.Kept, name)
		return
	}
	err := p.ignore.Check(ctx, name)
	if err == nil {
		err = give(name)
	}
	if err != nil {
		p.skip(name, reason(err))
		return
	}
	p.done[name] = true
}

// reason is an error without the operation and path the standard library
// puts in front, which the report names already.
func reason(err error) string {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err.Error()
	}
	return err.Error()
}

func (p *provisioning) copy(name string) error {
	src, err := p.from.Open(name)
	if err != nil {
		return err
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("not a file")
	}
	if err := mkdirs(p.to, path.Dir(name)); err != nil {
		return err
	}
	dst, err := p.to.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	if closeErr := dst.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = p.to.Remove(name)
		return err
	}
	p.report.Copied = append(p.report.Copied, name)
	return nil
}

func (p *provisioning) link(name string) error {
	// Only to what is inside the main checkout, links followed.
	if _, err := p.from.Stat(name); err != nil {
		return err
	}
	if err := mkdirs(p.to, path.Dir(name)); err != nil {
		return err
	}
	if err := p.to.Symlink(p.target(name), name); err != nil {
		return err
	}
	p.report.Linked = append(p.report.Linked, name)
	return nil
}

func mkdirs(root *os.Root, dir string) error {
	if dir == "." || dir == "" {
		return nil
	}
	return root.MkdirAll(dir, 0o755)
}

// expand is what a pattern matches in the main checkout, as Yggdrasil's
// patterns do: from the top of the repository, * and [..] within a name.
// ** is any folders, which Yggdrasil documents and does not do; it never
// goes into .git or node_modules. With files, a folder is every file in it.
func expand(root *os.Root, pattern string, files bool) ([]string, error) {
	if strings.Contains(pattern, "**") {
		return expandDeep(root.FS(), pattern)
	}
	matches, err := match(root, pattern)
	if err != nil || !files {
		return matches, err
	}
	var out []string
	for _, name := range matches {
		info, err := root.Lstat(name)
		if err != nil || !info.IsDir() {
			out = append(out, name)
			continue
		}
		if err := walkFiles(root.FS(), name, func(name string) bool { return name == ".git" }, func(name string) { out = append(out, name) }); err != nil {
			return out, err
		}
	}
	return out, nil
}

// match is what a pattern with no ** matches.
func match(root *os.Root, pattern string) ([]string, error) {
	if strings.ContainsAny(pattern, `*?[\`) {
		return fs.Glob(root.FS(), pattern)
	}
	_, err := root.Lstat(pattern)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New(reason(err))
	}
	return []string{pattern}, nil
}

// matchOrNone is match for a caller that expand tells of what is wrong.
func matchOrNone(root *os.Root, pattern string) []string {
	names, err := match(root, pattern)
	if err != nil {
		return nil
	}
	return names
}

// expandDeep is the files a pattern with ** matches.
func expandDeep(fsys fs.FS, pattern string) ([]string, error) {
	var matches []string
	base, _ := doublestar.SplitPattern(pattern)
	err := walkFiles(fsys, base, func(name string) bool { return name == ".git" || name == "node_modules" }, func(name string) {
		if ok, _ := doublestar.Match(pattern, name); ok {
			matches = append(matches, name)
		}
	})
	return matches, err
}

// walkFiles calls found with every file under dir, in order, leaving out
// the folders skipped. A missing dir has none.
func walkFiles(fsys fs.FS, dir string, skipped func(name string) bool, found func(name string)) error {
	return fs.WalkDir(fsys, dir, func(name string, d fs.DirEntry, err error) error {
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil
		case err != nil:
			return errors.New(reason(err))
		case d.IsDir() && name != dir && skipped(d.Name()):
			return fs.SkipDir
		case d.IsDir():
			return nil
		}
		found(name)
		return nil
	})
}
