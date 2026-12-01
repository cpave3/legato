package gitrepo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// FileStatus is what happened to a changed file.
type FileStatus string

const (
	FileAdded     FileStatus = "added"
	FileModified  FileStatus = "modified"
	FileDeleted   FileStatus = "deleted"
	FileRenamed   FileStatus = "renamed"
	FileUntracked FileStatus = "untracked"
)

const (
	// MaxChangedFiles is how many files each list of Changes holds.
	MaxChangedFiles = 2000
	// MaxChangeCommits is how many commits Changes holds.
	MaxChangeCommits = 500

	maxIndex         = 256 << 20
	maxGitOutput     = 32 << 20
	maxCountedFile   = 1 << 20
	maxCountedInAll  = 16 << 20
	changesTimeLimit = 20 * time.Second
)

var (
	// ErrNoBase: the checkout has no origin/HEAD, main or master that its
	// HEAD shares history with.
	ErrNoBase = errors.New("no base branch to compare with")
	// ErrNoCommit: the commit to compare is not in the checkout.
	ErrNoCommit = errors.New("the commit is not in the checkout")
)

// ChangedFile is one changed file, its lines counted. A binary file, and
// an untracked one too big to count, has no lines.
type ChangedFile struct {
	Path string
	// OldPath is what a renamed file was called.
	OldPath string
	Status  FileStatus
	Added   int
	Removed int
	Binary  bool
}

// ChangeCommit is one commit since the base.
type ChangeCommit struct {
	SHA     string
	Subject string
	Time    time.Time
}

// Changes is what a checkout changed since Base.
type Changes struct {
	// Branch is the branch checked out, "" when detached.
	Branch, Head string
	// Base is the commit compared with; BaseRef the branch it was found
	// from, "" for one given.
	Base, BaseRef string
	// Committed is Base to Head; Uncommitted is Head to the working tree,
	// untracked files included. Both sorted by path.
	Committed, Uncommitted []ChangedFile
	// Commits are those Head has and Base has not, newest first.
	Commits []ChangeCommit
	// Truncated says a list was cut at its limit.
	Truncated bool
}

// Changes reads what the checkout holding dir changed: since from, a
// commit, or since it left its base branch (origin's default, else main or
// master) when from is empty.
//
// An agent can write its checkout, so git never runs with the checkout's
// own git folder: its configuration can name programs to run (a filter, an
// fsmonitor). git runs on a scratch folder with no configuration, which
// borrows the checkout's objects and holds a copy of its index. Nothing in
// the checkout is written.
func (r Runner) Changes(ctx context.Context, dir, from string) (Changes, error) {
	ctx, cancel := context.WithTimeout(ctx, changesTimeLimit)
	defer cancel()
	checkout, err := openCheckout(dir)
	if err != nil {
		return Changes{}, err
	}
	defer checkout.Close()
	var out Changes
	if out.Branch, out.Head, err = headIn(checkout.gitDir, checkout.refs); err != nil {
		return Changes{}, err
	}
	if out.Head == "" {
		return Changes{}, fmt.Errorf("%w: nothing is committed yet", ErrNoCommit)
	}
	scratch, err := r.scratchOf(ctx, checkout, out.Head)
	if err != nil {
		return Changes{}, err
	}
	defer os.RemoveAll(scratch.dir)

	if from != "" {
		if !objectName.MatchString(from) || !scratch.has(ctx, from) {
			return Changes{}, fmt.Errorf("%w: %.40q", ErrNoCommit, from)
		}
		out.Base = from
	} else if out.Base, out.BaseRef, err = scratch.mergeBase(ctx, checkout.refs, out.Head); err != nil {
		return Changes{}, err
	}
	if out.Committed, err = scratch.diff(ctx, out.Base, out.Head); err != nil {
		return Changes{}, err
	}
	if out.Uncommitted, err = scratch.diff(ctx, out.Head); err != nil {
		return Changes{}, err
	}
	untracked, err := scratch.untracked(ctx)
	if err != nil {
		return Changes{}, err
	}
	out.Uncommitted = append(out.Uncommitted, untracked...)
	if out.Commits, err = scratch.commits(ctx, out.Base, out.Head); err != nil {
		return Changes{}, err
	}
	for _, files := range []*[]ChangedFile{&out.Committed, &out.Uncommitted} {
		sort.SliceStable(*files, func(i, j int) bool { return (*files)[i].Path < (*files)[j].Path })
		if len(*files) > MaxChangedFiles {
			*files, out.Truncated = (*files)[:MaxChangedFiles], true
		}
	}
	if len(out.Commits) > MaxChangeCommits {
		out.Commits, out.Truncated = out.Commits[:MaxChangeCommits], true
	}
	countUntracked(checkout.dir, out.Uncommitted)
	return out, nil
}

// checkoutDirs is a checkout's git folders, opened so that nothing read
// through them leaves them: gitDir its own, refs the one that holds the
// branches and objects (the main checkout's, for a linked worktree).
type checkoutDirs struct {
	dir          string
	gitDir, refs *os.Root
	refsPath     string
}

func (c checkoutDirs) Close() {
	c.gitDir.Close()
	if c.refs != c.gitDir {
		c.refs.Close()
	}
}

func openCheckout(dir string) (checkoutDirs, error) {
	checkout, linked, err := findCheckout(dir)
	if err != nil {
		return checkoutDirs{}, err
	}
	if linked {
		return openLinked(checkout)
	}
	gitDir, err := openGitDir(checkout)
	if err != nil {
		return checkoutDirs{}, err
	}
	return checkoutDirs{dir: checkout, gitDir: gitDir, refs: gitDir, refsPath: filepath.Join(checkout, ".git")}, nil
}

// scratchRepo is a git folder of Legato's own over a checkout's working
// tree and objects.
type scratchRepo struct {
	runner        Runner
	dir, checkout string
}

func (r Runner) scratchOf(ctx context.Context, checkout checkoutDirs, head string) (_ scratchRepo, err error) {
	objects := filepath.Join(checkout.refsPath, "objects")
	if strings.ContainsAny(objects, "\n\"") {
		return scratchRepo{}, fmt.Errorf("the checkout's path cannot be used: %q", objects)
	}
	dir, err := os.MkdirTemp("", "legato-changes-")
	if err != nil {
		return scratchRepo{}, err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(dir)
		}
	}()
	format := "sha1"
	if len(head) == 64 {
		format = "sha256"
	}
	if _, err := r.run(ctx, "", nil, "init", "-q", "--bare", "--template=", "--object-format="+format, dir); err != nil {
		return scratchRepo{}, err
	}
	for name, text := range map[string]string{"objects/info/alternates": objects + "\n", "HEAD": head + "\n"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700); err != nil {
			return scratchRepo{}, err
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			return scratchRepo{}, err
		}
	}
	// The index, the checkout's own list of ignored files, and where a
	// shallow clone's history ends.
	for _, f := range []struct {
		root *os.Root
		name string
	}{{checkout.gitDir, "index"}, {checkout.refs, "info/exclude"}, {checkout.refs, "shallow"}} {
		if err := copyRegular(f.root, f.name, filepath.Join(dir, f.name)); err != nil {
			return scratchRepo{}, err
		}
	}
	return scratchRepo{runner: r, dir: dir, checkout: checkout.dir}, nil
}

// copyRegular copies a regular file out of root; a missing one is none.
func copyRegular(root *os.Root, name, dest string) error {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > maxIndex {
		return fmt.Errorf("%s is not a file that can be read", name)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return err
	}
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, io.LimitReader(f, maxIndex))
	return errors.Join(err, out.Close())
}

// git runs git on the scratch folder and returns its output as it is.
func (s scratchRepo) git(ctx context.Context, args ...string) (string, error) {
	full := append(append([]string{}, hardened...), "-c", "core.bare=false", "-c", "core.quotePath=false",
		"--git-dir", s.dir, "--work-tree", s.checkout)
	cmd := exec.CommandContext(ctx, s.runner.git(), append(full, args...)...)
	cmd.Dir = s.checkout
	cmd.Env = append(s.runner.env(), "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_ATTR_NOSYSTEM=1")
	cmd.WaitDelay = time.Second
	stdout := &limitedBuffer{limit: maxGitOutput}
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, lastLine(stderr.String()))
	}
	return stdout.String(), nil
}

// limitedBuffer fails the write that takes it past its limit, which ends
// the program writing.
type limitedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > b.limit {
		return 0, errors.New("git wrote too much")
	}
	return b.Buffer.Write(p)
}

func (s scratchRepo) has(ctx context.Context, commit string) bool {
	_, err := s.git(ctx, "cat-file", "-e", commit+"^{commit}")
	return err == nil
}

// mergeBase is where head left its base branch, and that branch's name.
func (s scratchRepo) mergeBase(ctx context.Context, refs *os.Root, head string) (commit, name string, err error) {
	candidates := []string{"refs/remotes/origin/main", "refs/remotes/origin/master", "refs/heads/main", "refs/heads/master"}
	if data, err := readSmall(refs, "refs/remotes/origin/HEAD"); err == nil {
		if ref, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "ref: "); ok && strings.HasPrefix(ref, "refs/remotes/origin/") {
			candidates = append([]string{ref}, candidates...)
		}
	}
	for _, ref := range candidates {
		tip, ok, err := refCommit(refs, ref)
		if err != nil || !ok {
			continue
		}
		out, err := s.git(ctx, "merge-base", tip, head)
		if ctx.Err() != nil {
			return "", "", ctx.Err()
		}
		if base := strings.TrimSpace(out); err == nil && objectName.MatchString(base) {
			return base, strings.TrimPrefix(strings.TrimPrefix(ref, "refs/remotes/"), "refs/heads/"), nil
		}
	}
	return "", "", ErrNoBase
}

// diff lists what changed between two commits, or between one and the
// working tree. A submodule's own working tree is not looked at: git would
// run in it, with its configuration.
func (s scratchRepo) diff(ctx context.Context, commits ...string) ([]ChangedFile, error) {
	args := append([]string{"diff", "--raw", "--numstat", "-z", "-M", "--no-abbrev", "--no-ext-diff", "--no-textconv",
		"--ignore-submodules=dirty"}, commits...)
	out, err := s.git(ctx, append(args, "--")...)
	if err != nil {
		return nil, err
	}
	return parseDiff(out)
}

// parseDiff reads git's --raw --numstat -z: every file's raw entry, then
// every file's line counts.
func parseDiff(out string) ([]ChangedFile, error) {
	fields := strings.Split(out, "\x00")
	next := func() (string, bool) {
		if len(fields) == 0 {
			return "", false
		}
		f := fields[0]
		fields = fields[1:]
		return f, true
	}
	var files []ChangedFile
	at := map[string]int{}
	for {
		field, ok := next()
		if !ok || field == "" {
			return files, nil
		}
		if strings.HasPrefix(field, ":") {
			file, ok := rawEntry(field, next)
			if !ok {
				return nil, errors.New("git's diff could not be read")
			}
			at[file.Path] = len(files)
			files = append(files, file)
			continue
		}
		counts := strings.SplitN(field, "\t", 3)
		if len(counts) != 3 {
			return nil, errors.New("git's diff could not be read")
		}
		path := counts[2]
		if path == "" { // a rename: its old and new paths follow
			_, _ = next()
			path, _ = next()
		}
		i, ok := at[path]
		if !ok {
			continue
		}
		if counts[0] == "-" {
			files[i].Binary = true
			continue
		}
		files[i].Added, _ = strconv.Atoi(counts[0])
		files[i].Removed, _ = strconv.Atoi(counts[1])
	}
}

func rawEntry(field string, next func() (string, bool)) (ChangedFile, bool) {
	parts := strings.Fields(field)
	path, ok := next()
	if len(parts) != 5 || !ok {
		return ChangedFile{}, false
	}
	file := ChangedFile{Path: path, Status: FileModified}
	switch parts[4][0] {
	case 'A':
		file.Status = FileAdded
	case 'D':
		file.Status = FileDeleted
	case 'R':
		file.Status, file.OldPath = FileRenamed, path
		if file.Path, ok = next(); !ok {
			return ChangedFile{}, false
		}
	}
	return file, true
}

func (s scratchRepo) untracked(ctx context.Context) ([]ChangedFile, error) {
	out, err := s.git(ctx, "ls-files", "--others", "--exclude-standard", "-z", "--")
	if err != nil {
		return nil, err
	}
	var files []ChangedFile
	for _, path := range strings.Split(out, "\x00") {
		if path != "" {
			files = append(files, ChangedFile{Path: path, Status: FileUntracked})
		}
	}
	return files, nil
}

func (s scratchRepo) commits(ctx context.Context, base, head string) ([]ChangeCommit, error) {
	out, err := s.git(ctx, "log", "-z", "--no-show-signature", "--format=%H%x1f%ct%x1f%s", "-n", strconv.Itoa(MaxChangeCommits+1), head, "^"+base, "--")
	if err != nil {
		return nil, err
	}
	var commits []ChangeCommit
	for _, record := range strings.Split(out, "\x00") {
		parts := strings.SplitN(record, "\x1f", 3)
		if len(parts) != 3 {
			continue
		}
		seconds, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("the time of commit %s: %w", parts[0], err)
		}
		commits = append(commits, ChangeCommit{SHA: parts[0], Subject: strings.TrimSpace(parts[2]), Time: time.Unix(seconds, 0).UTC()})
	}
	return commits, nil
}

// countUntracked counts the lines of the untracked files, read from inside
// the checkout only and up to a limit: git counts only what it tracks.
func countUntracked(checkout string, files []ChangedFile) {
	root, err := os.OpenRoot(checkout)
	if err != nil {
		return
	}
	defer root.Close()
	left := int64(maxCountedInAll)
	for i := range files {
		if files[i].Status != FileUntracked || left <= 0 {
			continue
		}
		// A link is listed, not followed.
		if info, err := root.Lstat(files[i].Path); err != nil || !info.Mode().IsRegular() {
			continue
		}
		data, ok := readCounted(root, files[i].Path)
		if !ok {
			continue
		}
		left -= int64(len(data))
		if bytes.IndexByte(data, 0) >= 0 {
			files[i].Binary = true
			continue
		}
		files[i].Added = bytes.Count(data, []byte("\n"))
		if len(data) > 0 && data[len(data)-1] != '\n' {
			files[i].Added++
		}
	}
}

func readCounted(root *os.Root, name string) ([]byte, bool) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxCountedFile {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, maxCountedFile))
	return data, err == nil
}
