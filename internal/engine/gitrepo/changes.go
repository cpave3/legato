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
	// ErrTimeLimit: reading the changes took longer than its time limit.
	ErrTimeLimit = errors.New("reading the changes took too long")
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
func (r Runner) Changes(ctx context.Context, dir, from string) (_ Changes, err error) {
	ctx, cancel := context.WithTimeout(ctx, changesTimeLimit)
	defer cancel()
	defer func() {
		if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = fmt.Errorf("%w: %w", ErrTimeLimit, err)
		}
	}()
	checkout, err := openCheckout(dir)
	if err != nil {
		return Changes{}, err
	}
	defer checkout.Close()
	branch, head, err := headIn(checkout.gitDir, checkout.refs)
	if err != nil {
		return Changes{}, err
	}
	if head == "" {
		return Changes{}, fmt.Errorf("%w: nothing is committed yet", ErrNoCommit)
	}
	scratch, err := r.scratchOf(ctx, checkout, head)
	if err != nil {
		return Changes{}, err
	}
	defer os.RemoveAll(scratch.dir)
	base, baseRef, err := scratch.base(ctx, checkout.refs, head, from)
	if err != nil {
		return Changes{}, err
	}
	out, err := scratch.changes(ctx, base, head)
	out.Branch, out.BaseRef = branch, baseRef
	return out, err
}

// base is the commit to compare head with: from, else where head left its
// base branch, with that branch's name.
func (s scratchRepo) base(ctx context.Context, refs *os.Root, head, from string) (commit, name string, err error) {
	if from == "" {
		return s.mergeBase(ctx, refs, head)
	}
	if !objectName.MatchString(from) || !s.has(ctx, from) {
		return "", "", fmt.Errorf("%w: %.40q", ErrNoCommit, from)
	}
	return from, "", nil
}

// changes reads what changed from base to head, and from head to the
// working tree.
func (s scratchRepo) changes(ctx context.Context, base, head string) (Changes, error) {
	committed, err := s.diff(ctx, base, head)
	if err != nil {
		return Changes{}, err
	}
	uncommitted, err := s.diff(ctx, head)
	if err != nil {
		return Changes{}, err
	}
	untracked, err := s.untracked(ctx)
	if err != nil {
		return Changes{}, err
	}
	commits, err := s.commits(ctx, base, head)
	if err != nil {
		return Changes{}, err
	}
	out := Changes{Head: head, Base: base, Truncated: len(commits) > MaxChangeCommits}
	out.Commits = commits[:min(len(commits), MaxChangeCommits)]
	out.Committed = out.list(committed)
	out.Uncommitted = out.list(append(uncommitted, untracked...))
	countUntracked(s.checkout, out.Uncommitted)
	return out, nil
}

// list sorts files by path and cuts them at MaxChangedFiles, noting it.
func (c *Changes) list(files []ChangedFile) []ChangedFile {
	sort.SliceStable(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	c.Truncated = c.Truncated || len(files) > MaxChangedFiles
	return files[:min(len(files), MaxChangedFiles)]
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
	if err := r.initScratch(ctx, dir, objects, head); err != nil {
		return scratchRepo{}, err
	}
	// The index, the checkout's own list of ignored files, and where a
	// shallow clone's history ends.
	err = errors.Join(
		copyRegular(checkout.gitDir, "index", filepath.Join(dir, "index")),
		copyRegular(checkout.refs, "info/exclude", filepath.Join(dir, "info/exclude")),
		copyRegular(checkout.refs, "shallow", filepath.Join(dir, "shallow")))
	return scratchRepo{runner: r, dir: dir, checkout: checkout.dir}, err
}

// initScratch makes an empty git folder at dir, at head, that borrows
// objects.
func (r Runner) initScratch(ctx context.Context, dir, objects, head string) error {
	format := "sha1"
	if len(head) == 64 {
		format = "sha256"
	}
	if _, err := r.run(ctx, "", nil, "init", "-q", "--bare", "--template=", "--object-format="+format, dir); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(dir, "objects", "info"), 0o700); err != nil {
		return err
	}
	return errors.Join(
		os.WriteFile(filepath.Join(dir, "objects", "info", "alternates"), []byte(objects+"\n"), 0o600),
		os.WriteFile(filepath.Join(dir, "HEAD"), []byte(head+"\n"), 0o600))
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
	for _, ref := range baseRefs(refs) {
		tip, ok, err := refCommit(refs, ref)
		if err != nil || !ok {
			continue
		}
		// No common history is git's exit 1: the next branch is tried.
		out, err := s.git(ctx, "merge-base", tip, head)
		var exit *exec.ExitError
		if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 1) {
			return "", "", err
		}
		if base := strings.TrimSpace(out); objectName.MatchString(base) {
			return base, strings.TrimPrefix(strings.TrimPrefix(ref, "refs/remotes/"), "refs/heads/"), nil
		}
	}
	if ctx.Err() != nil {
		return "", "", ctx.Err()
	}
	return "", "", ErrNoBase
}

// baseRefs are the refs that may be a checkout's base branch, best first.
func baseRefs(refs *os.Root) []string {
	list := []string{"refs/remotes/origin/main", "refs/remotes/origin/master", "refs/heads/main", "refs/heads/master"}
	data, err := readSmall(refs, "refs/remotes/origin/HEAD")
	if err != nil {
		return list
	}
	ref, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "ref: ")
	if !ok || !strings.HasPrefix(ref, "refs/remotes/origin/") {
		return list
	}
	return append([]string{ref}, list...)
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

// errDiff is git's diff in a shape it does not have.
var errDiff = errors.New("git's diff could not be read")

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
	for field, _ := next(); field != ""; field, _ = next() {
		if strings.HasPrefix(field, ":") {
			file, ok := rawEntry(field, next)
			if !ok {
				return nil, errDiff
			}
			at[file.Path] = len(files)
			files = append(files, file)
			continue
		}
		counts, path, ok := countEntry(field, next)
		if !ok {
			return nil, errDiff
		}
		if i, ok := at[path]; ok {
			files[i].Added, files[i].Removed, files[i].Binary = counts.Added, counts.Removed, counts.Binary
		}
	}
	return files, nil
}

// countEntry reads a file's line counts: "-" for both of a binary file.
func countEntry(field string, next func() (string, bool)) (counts ChangedFile, path string, ok bool) {
	parts := strings.SplitN(field, "\t", 3)
	if len(parts) != 3 {
		return ChangedFile{}, "", false
	}
	if path = parts[2]; path == "" { // a rename: its old and new paths follow
		_, _ = next()
		path, _ = next()
	}
	if parts[0] == "-" {
		return ChangedFile{Binary: true}, path, true
	}
	added, errAdded := strconv.Atoi(parts[0])
	removed, errRemoved := strconv.Atoi(parts[1])
	return ChangedFile{Added: added, Removed: removed}, path, errAdded == nil && errRemoved == nil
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
	left := maxCountedInAll
	for i := range files {
		if files[i].Status == FileUntracked && left > 0 {
			left -= files[i].count(root)
		}
	}
}

// count counts an untracked file's lines, and returns how much it read. A
// link is listed, not followed.
func (f *ChangedFile) count(root *os.Root) int {
	if info, err := root.Lstat(f.Path); err != nil || !info.Mode().IsRegular() {
		return 0
	}
	data, ok := readCounted(root, f.Path)
	if !ok {
		return 0
	}
	if f.Binary = bytes.IndexByte(data, 0) >= 0; !f.Binary {
		f.Added = bytes.Count(data, []byte("\n"))
		if len(data) > 0 && data[len(data)-1] != '\n' {
			f.Added++
		}
	}
	return len(data)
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

// Place is where a checkout and its git folder are on disk.
type Place struct {
	// Checkout is the checkout's top folder.
	Checkout string
	// GitDir is the git folder that holds its objects and branches: inside
	// Checkout, or a linked worktree's main git folder.
	GitDir string
}

// PlaceOf finds the checkout holding dir. A linked worktree counts only when
// the git folder it names names it back, as git keeps them: its .git file
// can be written by whoever works in it, and could name any repository.
func PlaceOf(dir string) (Place, error) {
	checkout, linked, err := findCheckout(dir)
	if err != nil {
		return Place{}, err
	}
	if !linked {
		return Place{Checkout: checkout, GitDir: filepath.Join(checkout, ".git")}, nil
	}
	dirs, err := openLinked(checkout)
	if err != nil {
		return Place{}, err
	}
	defer dirs.Close()
	back, err := readSmall(dirs.gitDir, "gitdir")
	if err != nil {
		return Place{}, fmt.Errorf("the git folder %s names does not name it back: %w", checkout, err)
	}
	if !samePath(strings.TrimSpace(string(back)), filepath.Join(checkout, ".git")) {
		return Place{}, fmt.Errorf("the git folder %s names is another checkout's", checkout)
	}
	// Whoever wrote the .git file could have written that git folder too,
	// and its commondir could name any folder. The main git folder is one
	// that git keeps the worktree's folder in, as worktrees/<name>.
	if err := mainGitFolder(dirs); err != nil {
		return Place{}, fmt.Errorf("the git folder %s names: %w", checkout, err)
	}
	return Place{Checkout: checkout, GitDir: filepath.Clean(dirs.refsPath)}, nil
}

// mainGitFolder checks that a linked worktree's main git folder holds its
// git folder, as worktrees/<name>, and is a git folder.
func mainGitFolder(dirs checkoutDirs) error {
	gitDir := filepath.Clean(dirs.gitDir.Name())
	if dirs.refs != dirs.gitDir {
		parent := filepath.Dir(gitDir)
		if filepath.Base(parent) != "worktrees" || !samePath(filepath.Dir(parent), filepath.Clean(dirs.refsPath)) {
			return errors.New("its main git folder does not hold it")
		}
	}
	for name, dir := range map[string]bool{"HEAD": false, "objects": true, "refs": true} {
		info, err := dirs.refs.Lstat(name)
		if err != nil || info.IsDir() != dir || (!dir && !info.Mode().IsRegular()) {
			return fmt.Errorf("its main git folder has no %s", name)
		}
	}
	return nil
}

func samePath(a, b string) bool {
	if a == b {
		return true
	}
	realA, errA := filepath.EvalSymlinks(a)
	realB, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && realA == realB
}
