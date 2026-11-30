package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

// fakeCommitGit answers for the commits it has, and says what it was asked
// of; it waits for hold, when there is one.
type fakeCommitGit struct {
	mu    sync.Mutex
	asked []string
	known bool
	hold  chan struct{}
}

func (g *fakeCommitGit) Contains(_ context.Context, gitDir, _, _ string) (bool, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.hold != nil {
		<-g.hold
	}
	g.asked = append(g.asked, gitDir)
	return true, g.known
}

// reads are what git was asked of since the last call.
func (g *fakeCommitGit) reads() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	asked := g.asked
	g.asked = nil
	return asked
}

// containment is one of a data folder with a copy of Acme/Widget, on a clock.
func containment(t *testing.T, git CommitGit) (c *CommitContainment, copied string, now *time.Time) {
	t.Helper()
	dir := t.TempDir()
	copied = filepath.Join(dir, "repos", "Acme", "Widget.git")
	if err := os.MkdirAll(copied, 0o755); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 30, 6, 0, 0, 0, time.UTC)
	c = NewCommitContainment(CommitContainmentOptions{DataDir: dir, Git: git, OwnRepo: "acme/widget", MaxAge: 10 * time.Minute, Now: func() time.Time { return at }})
	return c, copied, &at
}

// The cache's copy is found however its repository was named, and an answer is
// asked for once; none is asked for again a minute later.
func TestContainmentIsAnsweredFromTheCacheOnce(t *testing.T) {
	t.Parallel()
	ctx, git := context.Background(), &fakeCommitGit{}
	c, copied, now := containment(t, git)
	for _, repo := range []string{"acme/other", "other/widget", "acme/..", "acme"} {
		if _, known := c.Contains(ctx, repo, "a", "b"); known || len(git.reads()) != 0 {
			t.Errorf("%s: known", repo)
		}
	}
	ask := func(want bool, reads ...string) {
		t.Helper()
		contains, known := c.Contains(ctx, "acme/widget", "a", "b")
		if got := git.reads(); contains != want || known != want || !slices.Equal(got, reads) {
			t.Errorf("at %s: %v, %v, asked of %v, want %v", now, contains, known, got, reads)
		}
	}
	ask(false, copied)
	ask(false)
	*now = now.Add(time.Minute)
	ask(false, copied)
	git.known = true
	*now = now.Add(time.Minute)
	ask(true, copied)
	*now = now.Add(time.Hour)
	ask(true)
}

// What is remembered is told at once, and git is asked beside the caller: it
// keeps nobody waiting, and is asked once at a time.
func TestWhatIsRememberedWaitsForNoGit(t *testing.T) {
	t.Parallel()
	git := &fakeCommitGit{known: true, hold: make(chan struct{})}
	c, _, _ := containment(t, git)
	for range 3 {
		if _, known := c.Contained("acme/widget", "a", "b"); known {
			t.Error("known before git answered")
		}
	}
	close(git.hold)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if contains, known := c.Contained("acme/widget", "a", "b"); known {
			if reads := git.reads(); !contains || len(reads) != 1 {
				t.Errorf("%v, asked %v", contains, reads)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("never known")
		}
		time.Sleep(time.Millisecond)
	}
}

// While a commit of Legato's own repository is not in the cache, that is asked
// to be fetched, beside the caller, once in its max_age; what it brings is
// seen at once. No other repository is.
func TestACommitThatIsNotInTheCacheHasItFetched(t *testing.T) {
	t.Parallel()
	ctx, git := context.Background(), &fakeCommitGit{}
	c, _, now := containment(t, git)
	if err := os.MkdirAll(filepath.Join(c.opts.DataDir, "repos", "acme", "other.git"), 0o755); err != nil {
		t.Fatal(err)
	}
	fetched := make(chan string, 8)
	fail := errors.New("no credential")
	done := make(chan struct{})
	c.SetRefresh(func(_ context.Context, repo string) error {
		fetched <- repo
		<-done
		return fail
	})
	ask := func(repo string) bool {
		_, known := c.Contains(ctx, repo, "a", "b")
		return known
	}
	want := func(repos ...string) {
		t.Helper()
		for _, repo := range repos {
			select {
			case got := <-fetched:
				if got != repo {
					t.Errorf("fetched %s, want %s", got, repo)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("at %s: nothing fetched", now)
			}
		}
		select {
		case got := <-fetched:
			t.Errorf("at %s: fetched %s", now, got)
		case <-time.After(20 * time.Millisecond):
		}
	}
	ask("acme/other")
	want()
	ask("acme/widget")
	ask("acme/widget")
	want("Acme/Widget")
	close(done)
	*now = now.Add(9 * time.Minute)
	ask("acme/widget")
	want()
	*now = now.Add(time.Minute)
	ask("acme/widget")
	want("Acme/Widget")

	c.SetRefresh(func(context.Context, string) error {
		git.mu.Lock()
		defer git.mu.Unlock()
		git.known = true
		return nil
	})
	*now = now.Add(10 * time.Minute)
	if ask("acme/widget") {
		t.Error("known before it was fetched")
	}
	for deadline := time.Now().Add(5 * time.Second); !ask("acme/widget"); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("what was fetched is not seen")
		}
	}
}
