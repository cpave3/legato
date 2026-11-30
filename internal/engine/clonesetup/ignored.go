package clonesetup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

const (
	// maxIndex is the most of a clone's index that is read.
	maxIndex = 256 << 20
	// ignoreTimeout is the longest git may take to say whether it ignores
	// one file.
	ignoreTimeout = 20 * time.Second
)

// ignoreCheck asks git whether a clone ignores a file. An agent may have
// changed anything in the clone's .git (its config names programs git
// runs), so git is run in an empty repository of its own, with the clone as
// its working tree and a copy of the clone's index: it reads the clone's
// .gitignore files and what the clone tracks, and nothing else. What only
// this machine ignores (its own excludes file, .git/info/exclude) does not
// count, since the agent's git may not ignore it.
type ignoreCheck struct {
	dir, clone string
}

func newIgnoreCheck(ctx context.Context, root *os.Root, clone string) (*ignoreCheck, error) {
	dir, err := os.MkdirTemp("", "legato-clone-ignore-")
	if err != nil {
		return nil, err
	}
	c := &ignoreCheck{dir: dir, clone: clone}
	if out, err := c.git(ctx, "init", "--quiet", "--bare", "--template=", c.repo()).CombinedOutput(); err != nil {
		c.Close()
		return nil, fmt.Errorf("asking git what the clone ignores: %w: %s", err, out)
	}
	if err := copyIndex(root, filepath.Join(c.repo(), "index")); err != nil {
		c.Close()
		return nil, fmt.Errorf("reading the clone's index: %w", err)
	}
	return c, nil
}

func (c *ignoreCheck) Close() { _ = os.RemoveAll(c.dir) }

func (c *ignoreCheck) repo() string { return filepath.Join(c.dir, "repo.git") }

func (c *ignoreCheck) git(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = c.dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + c.dir, "XDG_CONFIG_HOME=" + c.dir,
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "LC_ALL=C"}
	return cmd
}

// Check is nil for a file the clone's git ignores, and otherwise why it may
// not be given to the clone.
func (c *ignoreCheck) Check(ctx context.Context, name string) error {
	ctx, cancel := context.WithTimeout(ctx, ignoreTimeout)
	defer cancel()
	cmd := c.git(ctx, "--git-dir="+c.repo(), "--work-tree="+c.clone, "-c", "core.bare=false", "-c", "core.fsmonitor=false",
		"check-ignore", "--quiet", "--", "./"+name) // ./: a name is never pathspec magic
	cmd.Dir = c.clone
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return errors.New("git would track it: the clone's .gitignore does not ignore it")
	default:
		return errors.New("git could not say whether the clone ignores it")
	}
}

// copyIndex copies a clone's index, when it has one, as data: an agent may
// have put anything in its place.
func copyIndex(root *os.Root, to string) error {
	index, err := root.OpenFile(filepath.Join(".git", "index"), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer index.Close()
	info, err := index.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > maxIndex {
		return errors.New("not an index")
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, io.LimitReader(index, maxIndex))
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	return err
}
