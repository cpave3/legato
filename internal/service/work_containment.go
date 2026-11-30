package service

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// CommitGit says whether a commit of a repository on disk contains another,
// where it has both (gitrepo.Runner).
type CommitGit interface {
	Contains(ctx context.Context, gitDir, commit, other string) (contains, known bool)
}

// CommitContainmentOptions configure one.
type CommitContainmentOptions struct {
	// DataDir holds the repository cache.
	DataDir string
	Git     CommitGit
	// OwnRepo is Legato's own repository (owner/name): the one whose copy is
	// fetched when it has not got a commit, once in MaxAge
	// (repository_cache.max_age), by what SetRefresh gives.
	OwnRepo string
	MaxAge  time.Duration
	Now     func() time.Time
}

// CommitContainment answers from the repository cache whether a commit
// contains another (WorkEngineOptions.Contains), and remembers: it never
// changes. A repository with no copy, or whose copy has not got both commits
// yet, gives no answer, which is asked for again after containmentUnknown.
type CommitContainment struct {
	opts CommitContainmentOptions

	mu      sync.Mutex
	answers map[commitPair]commitAnswer
	// asking are those git is asked of beside a caller.
	asking    map[commitPair]bool
	refresh   func(ctx context.Context, repo string) error
	refreshed time.Time
}

// containmentUnknown is how long no answer is one.
const containmentUnknown = time.Minute

// commitPair is a commit of a repository, and the other it may contain.
type commitPair struct{ repo, commit, other string }

// commitAnswer is what git said, and when.
type commitAnswer struct {
	contains, known bool
	at              time.Time
}

// NewCommitContainment answers from the cache under a data folder.
func NewCommitContainment(opts CommitContainmentOptions) *CommitContainment {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &CommitContainment{opts: opts, answers: map[commitPair]commitAnswer{}, asking: map[commitPair]bool{}}
}

// SetRefresh gives what fetches a repository's copy, when it is older than
// its max_age (RepositoryService.Ensure).
func (c *CommitContainment) SetRefresh(refresh func(ctx context.Context, repo string) error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.refresh = refresh
}

// Contains says whether a commit of a repository contains another, asking git
// where that is not remembered.
func (c *CommitContainment) Contains(ctx context.Context, repo, commit, other string) (contains, known bool) {
	pair := commitPair{strings.ToLower(repo), commit, other}
	answer, remembered := c.remembered(pair)
	if !remembered {
		answer = c.ask(ctx, pair)
	}
	return answer.contains && answer.known, answer.known
}

// Contained says it where that is remembered, and asks git beside the caller
// where it is not: a later call has the answer.
func (c *CommitContainment) Contained(repo, commit, other string) (contains, known bool) {
	pair := commitPair{strings.ToLower(repo), commit, other}
	answer, remembered := c.remembered(pair)
	if !remembered && c.begin(pair) {
		go func() {
			c.ask(context.Background(), pair)
			c.mu.Lock()
			defer c.mu.Unlock()
			delete(c.asking, pair)
		}()
	}
	return answer.contains && answer.known, answer.known
}

// remembered is an answer that still holds.
func (c *CommitContainment) remembered(pair commitPair) (commitAnswer, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	answer, ok := c.answers[pair]
	return answer, ok && (answer.known || c.opts.Now().Sub(answer.at) < containmentUnknown)
}

// begin says nobody asks git of a pair yet, and that the caller does.
func (c *CommitContainment) begin(pair commitPair) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.asking[pair] {
		return false
	}
	c.asking[pair] = true
	return true
}

// ask asks git, and for what is missing.
func (c *CommitContainment) ask(ctx context.Context, pair commitPair) commitAnswer {
	answer := commitAnswer{at: c.opts.Now()}
	path := c.copyOf(pair.repo)
	if path != "" {
		answer.contains, answer.known = c.opts.Git.Contains(ctx, path, pair.commit, pair.other)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.answers[pair] = answer
	if !answer.known {
		c.askForCopy(pair.repo, path)
	}
	return answer
}

// askForCopy has the copy of Legato's own repository fetched beside the
// caller, named as its copy is, so that it is not made twice. The caller
// holds the lock.
func (c *CommitContainment) askForCopy(repo, path string) {
	now := c.opts.Now()
	if c.refresh == nil || !strings.EqualFold(repo, c.opts.OwnRepo) || now.Sub(c.refreshed) < max(c.opts.MaxAge, containmentUnknown) {
		return
	}
	c.refreshed = now
	named := c.opts.OwnRepo
	if path != "" {
		named = filepath.Base(filepath.Dir(path)) + "/" + strings.TrimSuffix(filepath.Base(path), ".git")
	}
	go c.fetch(c.refresh, named)
}

func (c *CommitContainment) fetch(refresh func(context.Context, string) error, repo string) {
	if err := refresh(context.Background(), repo); err != nil {
		log.Printf("work items: fetching %s for what runs: %v", repo, err)
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for pair, answer := range c.answers {
		if !answer.known && strings.EqualFold(pair.repo, repo) {
			delete(c.answers, pair)
		}
	}
}

// copyOf is the cache's copy of a repository, whatever case it was named in
// when it was made; "" for none.
func (c *CommitContainment) copyOf(repo string) string {
	if validRepo(repo) != nil {
		return ""
	}
	path := c.opts.DataDir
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
