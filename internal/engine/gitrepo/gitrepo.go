// Package gitrepo runs git for Legato's repository cache: bare clones and
// fetches that authenticate with a token, and clones for jobs that borrow
// the cache's objects.
//
// A token reaches git through a pipe the git process inherits, read by an
// askpass helper (the legato binary itself, see AskPass). It is never in an
// argument, an environment variable, a git configuration or a file.
//
// Every git process runs without the system and global configuration, with
// no credential helper, hooks or fsmonitor, so neither the person's own
// git settings nor anything planted in a repository runs with it.
package gitrepo

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
)

// AskPassEnv, set in git's environment, makes the program GIT_ASKPASS names
// answer as the askpass helper. Its value is the file descriptor the token
// is read from.
const AskPassEnv = "LEGATO_GIT_ASKPASS_FD"

// tokenFD is where git and its children find the token's pipe: the first of
// exec.Cmd's ExtraFiles.
const tokenFD = "3"

// tokenUser is the user name GitHub takes with an installation token.
const tokenUser = "x-access-token"

// IsAskPass says whether this process was started by git as Runner's
// askpass helper.
func IsAskPass(getenv func(string) string) bool { return getenv(AskPassEnv) != "" }

// AskPass answers git's prompt (its one argument): the user name for a
// "Username" prompt, and the token read from the inherited pipe for a
// "Password" prompt. It returns the process's exit code.
func AskPass(args []string, stdout, stderr io.Writer) int {
	prompt := strings.Join(args, " ")
	if strings.HasPrefix(prompt, "Username") {
		fmt.Fprintln(stdout, tokenUser)
		return 0
	}
	if !strings.HasPrefix(prompt, "Password") {
		fmt.Fprintln(stderr, "legato: git asked something other than a user name or password")
		return 1
	}
	pipe := os.NewFile(3, "token")
	if pipe == nil || os.Getenv(AskPassEnv) != tokenFD {
		fmt.Fprintln(stderr, "legato: no token was given to git")
		return 1
	}
	defer pipe.Close()
	token, err := bufio.NewReader(io.LimitReader(pipe, 1<<16)).ReadString('\n')
	token = strings.TrimSpace(token)
	if (err != nil && !errors.Is(err, io.EOF)) || token == "" {
		fmt.Fprintln(stderr, "legato: no token was given to git")
		return 1
	}
	fmt.Fprintln(stdout, token)
	return 0
}

// Runner runs git.
type Runner struct {
	// Git is the git binary; "git" when empty.
	Git string
	// AskPass is the program git runs for a password: the legato binary,
	// which answers as AskPass when AskPassEnv is set.
	AskPass string
}

func (r Runner) git() string {
	if r.Git == "" {
		return "git"
	}
	return r.Git
}

// hardened are the options every git process gets: no credential helper,
// no hooks, no fsmonitor.
var hardened = []string{"-c", "credential.helper=", "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false",
	"-c", "credential.username=" + tokenUser}

// keptEnv are the variables of Legato's own environment git keeps: what it
// needs to find programs and reach the network. No credential is one.
var keptEnv = []string{"PATH", "HOME", "LANG", "LC_ALL", "TZ", "TMPDIR",
	"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "NO_PROXY", "no_proxy",
	"SSL_CERT_FILE", "SSL_CERT_DIR", "GIT_SSL_CAINFO", "GIT_SSL_CAPATH"}

func (r Runner) env() []string {
	env := []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0"}
	for _, name := range keptEnv {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+v)
		}
	}
	return env
}

// run runs git with args in dir. With a token, git can ask for it once
// through the askpass helper.
func (r Runner) run(ctx context.Context, dir string, token []byte, args ...string) (string, error) {
	return r.runReporting(ctx, dir, token, nil, args...)
}

// runReporting is run, giving each line of git's progress to progress
// when it is set.
func (r Runner) runReporting(ctx context.Context, dir string, token []byte, progress func(Progress), args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, r.git(), append(append([]string{}, hardened...), args...)...)
	cmd.Dir = dir
	cmd.Env = r.env()
	var stdout bytes.Buffer
	stderr := &progressWriter{report: progress}
	cmd.Stdout, cmd.Stderr = &stdout, stderr
	if token != nil {
		if r.AskPass == "" {
			return "", errors.New("no askpass helper to give git the token")
		}
		read, write, err := os.Pipe()
		if err != nil {
			return "", err
		}
		defer read.Close()
		// A token is far smaller than a pipe's buffer: written whole before
		// git starts, and the write end closed so a second read ends.
		_, err = write.Write(append(append([]byte{}, token...), '\n'))
		write.Close()
		if err != nil {
			return "", err
		}
		cmd.ExtraFiles = []*os.File{read}
		cmd.Env = append(cmd.Env, "GIT_ASKPASS="+r.AskPass, AskPassEnv+"="+tokenFD)
	}
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, lastLine(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

// lastLine is the last line git wrote, which says what went wrong: not a
// line of its progress, which it ends with \r.
func lastLine(s string) string {
	lines := strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == '\r' })
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			if _, ok := ParseProgress(line); !ok {
				return line
			}
		}
	}
	return ""
}

// CloneBare makes a bare clone of url at dest holding its branches and
// tags. dest's remote keeps url, and fetches update its branches. progress,
// when set, is given git's progress as it goes.
func (r Runner) CloneBare(ctx context.Context, url, dest string, token []byte, progress func(Progress)) error {
	if _, err := r.runReporting(ctx, "", token, progress, "clone", progressFlag(progress), "--bare", url, dest); err != nil {
		return err
	}
	// A bare clone sets no fetch refspec: a later fetch would update nothing.
	_, err := r.run(ctx, "", nil, "--git-dir", dest, "config", "remote.origin.fetch", "+refs/heads/*:refs/heads/*")
	return err
}

// Fetch updates a bare clone's branches and tags from its remote, removing
// branches the remote no longer has. progress, when set, is given git's
// progress as it goes.
func (r Runner) Fetch(ctx context.Context, dir string, token []byte, progress func(Progress)) error {
	_, err := r.runReporting(ctx, "", token, progress, "--git-dir", dir, "fetch", progressFlag(progress), "--prune", "--tags", "origin")
	return err
}

// FetchRef fetches one ref of a bare clone's remote under the same name,
// such as a pull request's head (refs/pull/7/head), which Fetch leaves out.
func (r Runner) FetchRef(ctx context.Context, dir string, token []byte, ref string) error {
	if !strings.HasPrefix(ref, "refs/") || strings.ContainsAny(ref, ": \t\n") {
		return fmt.Errorf("%q is not a ref to fetch", ref)
	}
	_, err := r.run(ctx, "", token, "--git-dir", dir, "fetch", "--quiet", "origin", "+"+ref+":"+ref)
	return err
}

// progressFlag asks git for its progress when someone follows it: git
// writes none when its output is not a terminal unless asked.
func progressFlag(progress func(Progress)) string {
	if progress == nil {
		return "--quiet"
	}
	return "--progress"
}

// JobClone describes a clone made for one job.
type JobClone struct {
	// Cache is the bare clone whose objects the job's clone borrows.
	Cache string
	// Origin is the address the clone's origin names: the repository on
	// GitHub, not the cache.
	Origin string
	// Dest is where the clone is made; it must not exist.
	Dest string
	// Ref is the branch, tag or commit checked out; the cache's default
	// branch when empty.
	Ref string
	// PushURL, when set, is where origin's pushes go instead of Origin.
	PushURL string
	// NewBranch, when set, is the branch the clone ends on: origin's branch
	// of that name when there is one, else a new branch made at Ref that
	// tracks nothing (so a bare git push does not go to the base).
	NewBranch string
}

// CloneJob clones the cache into j.Dest, borrowing its objects, and checks
// out j.Ref: a branch as a local branch that tracks origin's, anything else
// detached; then j.NewBranch when set. It returns the branch checked out,
// "" when detached. A clone that fails is removed.
func (r Runner) CloneJob(ctx context.Context, j JobClone) (branch string, err error) {
	cache, err := filepath.Abs(j.Cache)
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(j.Dest)
		}
	}()
	if j.NewBranch != "" {
		if _, err := r.run(ctx, "", nil, "check-ref-format", "--branch", j.NewBranch); err != nil {
			return "", fmt.Errorf("%q is not a branch name git takes", j.NewBranch)
		}
	}
	if _, err := r.run(ctx, "", nil, "clone", "--quiet", "--no-checkout", "--reference", cache, "file://"+cache, j.Dest); err != nil {
		return "", err
	}
	in := func(args ...string) (string, error) { return r.run(ctx, j.Dest, nil, args...) }
	if _, err := in("remote", "set-url", "origin", j.Origin); err != nil {
		return "", err
	}
	if j.PushURL != "" {
		if _, err := in("config", "remote.origin.pushurl", j.PushURL); err != nil {
			return "", err
		}
	}
	ref := j.Ref
	if ref == "" {
		if ref, err = in("symbolic-ref", "--short", "HEAD"); err != nil {
			return "", err
		}
	}
	onOrigin := func(branch string) bool {
		_, err := in("rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+branch)
		return err == nil
	}
	if j.NewBranch != "" && onOrigin(j.NewBranch) {
		ref = j.NewBranch
	}
	if onOrigin(ref) {
		if _, err := in("checkout", "--quiet", "--force", "-B", ref, "--track", "origin/"+ref); err != nil {
			return "", err
		}
		branch = ref
	} else if _, err := in("checkout", "--quiet", "--force", "--detach", ref); err != nil {
		return "", fmt.Errorf("%s is no branch, tag or commit of the repository: %w", ref, err)
	}
	if j.NewBranch == "" || j.NewBranch == branch {
		return branch, nil
	}
	if _, err := in("checkout", "--quiet", "--no-track", "-b", j.NewBranch); err != nil {
		return "", err
	}
	return j.NewBranch, nil
}

var objectName = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// UnpushedTips lists the commits at the tips of a job clone's branches, and
// at a detached HEAD, that the cache does not have. The clone's refs are
// read as files: no git process runs in the clone, whose configuration and
// hooks the agent controls. A clone whose .git is not a plain folder is an
// error, so the caller keeps it.
func (r Runner) UnpushedTips(ctx context.Context, clone, cache string) ([]string, error) {
	gitDir := filepath.Join(clone, ".git")
	if info, err := os.Lstat(gitDir); err != nil {
		return nil, err
	} else if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a folder", gitDir)
	}
	tips := map[string]bool{}
	add := func(data []byte) {
		if sha := strings.TrimSpace(string(data)); objectName.MatchString(sha) {
			tips[sha] = true
		}
	}
	if head, err := readRegular(filepath.Join(gitDir, "HEAD")); err == nil {
		add(head)
	}
	if packed, err := readRegular(filepath.Join(gitDir, "packed-refs")); err == nil {
		for _, line := range strings.Split(string(packed), "\n") {
			if sha, ref, ok := strings.Cut(line, " "); ok && strings.HasPrefix(ref, "refs/heads/") {
				add([]byte(sha))
			}
		}
	}
	heads := filepath.Join(gitDir, "refs", "heads")
	err := filepath.WalkDir(heads, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == heads && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.Type().IsRegular() {
			if data, err := readRegular(path); err == nil {
				add(data)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var absent []string
	for sha := range tips {
		if _, err := r.run(ctx, "", nil, "--git-dir", cache, "cat-file", "-e", sha+"^{commit}"); err != nil {
			absent = append(absent, sha)
		}
	}
	sort.Strings(absent)
	return absent, nil
}

// readRegular reads a small regular file, never through a link. The open
// never blocks (a FIFO with no writer would), and what is read is checked
// on the descriptor, so a swap after a path check cannot slip through.
func readRegular(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readRegularFile(f, path)
}

// OriginURL is the address a bare clone fetches from.
func (r Runner) OriginURL(ctx context.Context, dir string) (string, error) {
	return r.run(ctx, "", nil, "--git-dir", dir, "config", "--get", "remote.origin.url")
}

// DefaultBranch is the branch a bare clone's HEAD names: the repository's
// default branch.
func (r Runner) DefaultBranch(ctx context.Context, dir string) (string, error) {
	return r.run(ctx, "", nil, "--git-dir", dir, "symbolic-ref", "--short", "HEAD")
}

// HasBranch says whether a bare clone has a branch of that name: in
// Legato's cache, whether the repository had it at the last fetch.
func (r Runner) HasBranch(ctx context.Context, dir, branch string) (bool, error) {
	if _, err := r.run(ctx, "", nil, "check-ref-format", "--branch", branch); err != nil {
		return false, fmt.Errorf("%q is not a branch name git takes", branch)
	}
	// for-each-ref matches whole segments: refs/heads/feature also lists
	// refs/heads/feature/x, so the exact name is looked for.
	out, err := r.run(ctx, "", nil, "--git-dir", dir, "for-each-ref", "--format=%(refname)", "refs/heads/"+branch)
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(out, "\n") {
		if line == "refs/heads/"+branch {
			return true, nil
		}
	}
	return false, nil
}

var commitID = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// Contains says whether a commit of a repository contains another: is it, or
// was made after it. Known is false where the repository has not got both.
func (r Runner) Contains(ctx context.Context, gitDir, commit, other string) (contains, known bool) {
	if !commitID.MatchString(commit) || !commitID.MatchString(other) {
		return false, false
	}
	out, err := r.run(ctx, "", nil, "--git-dir", gitDir, "rev-list", "--max-count=1", other, "^"+commit, "--")
	return err == nil && out == "", err == nil
}

// ErrBranchExists is a branch StartBranch will not make: one of that name
// is there already, and is not the one checked out.
var ErrBranchExists = errors.New("the branch exists")

// openGitDir opens a clone's .git folder so that nothing read or written
// through it can leave that folder, whatever links are planted in it.
func openGitDir(clone string) (*os.Root, error) {
	top, err := os.OpenRoot(clone)
	if err != nil {
		return nil, err
	}
	defer top.Close()
	gitDir, err := top.OpenRoot(".git")
	if err != nil {
		return nil, fmt.Errorf("%s has no .git folder of its own: %w", clone, err)
	}
	return gitDir, nil
}

// readSmall reads a small regular file in root. The open never blocks: an
// agent can write a checkout's .git, and a FIFO with no writer planted
// there would otherwise hang whoever reads it.
func readSmall(root *os.Root, name string) ([]byte, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readRegularFile(f, name)
}

// readRegularFile reads at most 16 MiB of f if it is a regular file.
func readRegularFile(f *os.File, name string) ([]byte, error) {
	if info, err := f.Stat(); err != nil {
		return nil, err
	} else if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	return io.ReadAll(io.LimitReader(f, 1<<24))
}

// branchCommit is the commit a branch is at, from its file or packed-refs;
// ok is false when there is no such branch.
func branchCommit(gitDir *os.Root, branch string) (commit string, ok bool, err error) {
	return refCommit(gitDir, "refs/heads/"+branch)
}

// refCommit is branchCommit for any ref, by its full name.
func refCommit(gitDir *os.Root, ref string) (commit string, ok bool, err error) {
	data, err := readSmall(gitDir, ref)
	switch {
	case err == nil:
		sha := strings.TrimSpace(string(data))
		if !objectName.MatchString(sha) {
			return "", true, fmt.Errorf("%s holds no commit", ref)
		}
		return sha, true, nil
	case !errors.Is(err, fs.ErrNotExist):
		return "", false, err
	}
	return packedCommit(gitDir, ref)
}

// packedCommit is refCommit for a ref kept in packed-refs.
func packedCommit(gitDir *os.Root, ref string) (commit string, ok bool, err error) {
	packed, err := readSmall(gitDir, "packed-refs")
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	for _, line := range strings.Split(string(packed), "\n") {
		sha, name, found := strings.Cut(line, " ")
		if !found || name != ref {
			continue
		}
		if !objectName.MatchString(sha) {
			return "", true, fmt.Errorf("%s holds no commit", ref)
		}
		return sha, true, nil
	}
	return "", false, nil
}

func head(gitDir *os.Root) (branch, commit string, err error) {
	return headIn(gitDir, gitDir)
}

// headIn reads HEAD from gitDir and the branch it names from refs: the
// same folder, except in a linked worktree, whose branches are its main
// checkout's.
func headIn(gitDir, refs *os.Root) (branch, commit string, err error) {
	data, err := readSmall(gitDir, "HEAD")
	if err != nil {
		return "", "", err
	}
	text := strings.TrimSpace(string(data))
	if ref, ok := strings.CutPrefix(text, "ref: "); ok {
		name, ok := strings.CutPrefix(ref, "refs/heads/")
		if !ok {
			return "", "", fmt.Errorf("HEAD names %s, which is not a branch", ref)
		}
		commit, _, err := branchCommit(refs, name)
		return name, commit, err
	}
	if !objectName.MatchString(text) {
		return "", "", errors.New("HEAD names no commit")
	}
	return "", text, nil
}

// Head reads which branch a clone has checked out ("" when detached) and
// the commit there ("" on a branch with no commits). It reads git's files:
// no git runs in the clone.
func Head(clone string) (branch, commit string, err error) {
	gitDir, err := openGitDir(clone)
	if err != nil {
		return "", "", err
	}
	defer gitDir.Close()
	return head(gitDir)
}

// ErrNoCheckout says a folder is in no git checkout.
var ErrNoCheckout = errors.New("not in a git checkout")

// HeadOf reads which branch the checkout holding dir has checked out (""
// when detached) and the commit there ("" on a branch with no commits): dir
// itself or the nearest folder above it with a .git, which may be a linked
// worktree's .git file. It reads git's files: no git runs in the checkout.
// A folder in no checkout is ErrNoCheckout.
func HeadOf(dir string) (branch, commit string, err error) {
	checkout, linked, err := findCheckout(dir)
	if err != nil {
		return "", "", err
	}
	if linked {
		return linkedHead(checkout)
	}
	return Head(checkout)
}

// findCheckout is dir, or the nearest folder above it, with a .git: a
// folder, or a file (linked says so) as a linked worktree has.
func findCheckout(dir string) (checkout string, linked bool, err error) {
	dir, err = filepath.Abs(dir)
	if err != nil {
		return "", false, err
	}
	for {
		info, err := os.Lstat(filepath.Join(dir, ".git"))
		if err == nil && (info.IsDir() || info.Mode().IsRegular()) {
			return dir, !info.IsDir(), nil
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", false, err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false, ErrNoCheckout
		}
		dir = parent
	}
}

// linkedHead reads the HEAD of a linked worktree.
func linkedHead(checkout string) (branch, commit string, err error) {
	dirs, err := openLinked(checkout)
	if err != nil {
		return "", "", err
	}
	defer dirs.Close()
	return headIn(dirs.gitDir, dirs.refs)
}

// openLinked opens the git folders of a linked worktree, whose .git file
// names its git folder ("gitdir: <path>"), and whose commondir file there
// names the main git folder that holds the branches.
func openLinked(checkout string) (checkoutDirs, error) {
	data, err := readRegular(filepath.Join(checkout, ".git"))
	if err != nil {
		return checkoutDirs{}, err
	}
	path, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
	if !ok {
		return checkoutDirs{}, fmt.Errorf("%s/.git names no git folder", checkout)
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(checkout, path)
	}
	gitDir, err := os.OpenRoot(path)
	if err != nil {
		return checkoutDirs{}, err
	}
	dirs := checkoutDirs{dir: checkout, gitDir: gitDir, refs: gitDir, refsPath: path}
	common, err := readSmall(gitDir, "commondir")
	if errors.Is(err, fs.ErrNotExist) {
		return dirs, nil
	}
	if err != nil {
		gitDir.Close()
		return checkoutDirs{}, err
	}
	dirs.refsPath = strings.TrimSpace(string(common))
	if !filepath.IsAbs(dirs.refsPath) {
		dirs.refsPath = filepath.Join(path, dirs.refsPath)
	}
	if dirs.refs, err = os.OpenRoot(dirs.refsPath); err != nil {
		gitDir.Close()
		return checkoutDirs{}, err
	}
	return dirs, nil
}

// StartBranch makes a branch at the commit a clone has checked out and
// checks it out, tracking nothing: a branch stacked on the current one.
// The working tree and index are not touched, so uncommitted changes stay,
// as with git switch -c. On the branch checked out it does nothing; one
// that exists elsewhere is ErrBranchExists. It writes git's files itself
// (the branch only if absent, HEAD through git's HEAD.lock), so no git runs
// in the clone and nothing written can land outside its .git folder.
func (r Runner) StartBranch(ctx context.Context, clone, branch string) error {
	if branch == "" || strings.HasPrefix(branch, "-") {
		return fmt.Errorf("%q is not a branch name", branch)
	}
	if _, err := r.run(ctx, "", nil, "check-ref-format", "--branch", branch); err != nil {
		return fmt.Errorf("%q is not a branch name: %w", branch, err)
	}
	gitDir, err := openGitDir(clone)
	if err != nil {
		return err
	}
	defer gitDir.Close()
	current, commit, err := head(gitDir)
	if err != nil {
		return err
	}
	if current == branch {
		return nil
	}
	if commit == "" {
		return errors.New("the clone has no commit to start a branch from")
	}
	if _, exists, err := branchCommit(gitDir, branch); err != nil {
		return err
	} else if exists {
		return fmt.Errorf("%w: %s", ErrBranchExists, branch)
	}

	ref := "refs/heads/" + branch
	if err := gitDir.MkdirAll(filepath.Dir(ref), 0o755); err != nil {
		return err
	}
	if err := writeNew(gitDir, ref, commit+"\n"); err != nil {
		return err
	}
	if err := writeNew(gitDir, "HEAD.lock", "ref: "+ref+"\n"); err != nil {
		_ = gitDir.Remove(ref)
		return err
	}
	if err := gitDir.Rename("HEAD.lock", "HEAD"); err != nil {
		_ = gitDir.Remove("HEAD.lock")
		_ = gitDir.Remove(ref)
		return err
	}
	return nil
}

// writeNew writes a file that must not exist yet, so a git busy in the
// clone is never overwritten.
func writeNew(root *os.Root, name, content string) error {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(content); err != nil {
		f.Close()
		_ = root.Remove(name)
		return err
	}
	return f.Close()
}
