package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// CommitGit says whether a commit of a repository on disk contains another,
// where it has both (gitrepo.Runner).
type CommitGit interface {
	Contains(ctx context.Context, gitDir, commit, other string) (contains, known bool)
}

// CommitContainment answers from the repository cache whether a commit
// contains another (WorkEngineOptions.Contains), and remembers: it never
// changes. A repository with no copy, or whose copy has not got both commits
// yet, gives no answer.
type CommitContainment struct {
	dataDir string
	git     CommitGit

	mu    sync.Mutex
	known map[[3]string]bool
}

// NewCommitContainment answers from the cache under a data folder.
func NewCommitContainment(dataDir string, git CommitGit) *CommitContainment {
	return &CommitContainment{dataDir: dataDir, git: git, known: map[[3]string]bool{}}
}

// Contains says whether a commit of a repository contains another.
func (c *CommitContainment) Contains(ctx context.Context, repo, commit, other string) (contains, known bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	asked := [3]string{strings.ToLower(repo), commit, other}
	if contains, known := c.known[asked]; known {
		return contains, true
	}
	path := c.copyOf(repo)
	if path == "" {
		return false, false
	}
	if contains, known = c.git.Contains(ctx, path, commit, other); known {
		c.known[asked] = contains
	}
	return contains, known
}

// copyOf is the cache's copy of a repository, whatever case it was named in
// when it was made; "" for none.
func (c *CommitContainment) copyOf(repo string) string {
	if validRepo(repo) != nil {
		return ""
	}
	path := c.dataDir
	for _, part := range []string{"repos", strings.Split(repo, "/")[0], strings.Split(repo, "/")[1] + ".git"} {
		if path = folderIn(path, part); path == "" {
			return ""
		}
	}
	return path
}

// folderIn is the folder of a name in another, ignoring case; "" for none.
func folderIn(dir, name string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		if entry.IsDir() && strings.EqualFold(entry.Name(), name) {
			return filepath.Join(dir, entry.Name())
		}
	}
	return ""
}
