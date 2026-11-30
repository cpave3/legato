package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

type fakeCommitGit struct {
	asked []string
	known bool
}

func (g *fakeCommitGit) Contains(_ context.Context, gitDir, _, _ string) (bool, bool) {
	g.asked = append(g.asked, gitDir)
	return true, g.known
}

// The cache's copy is found however its repository was named, and an answer is
// asked for once; none is asked for again.
func TestContainmentIsAnsweredFromTheCacheOnce(t *testing.T) {
	t.Parallel()
	ctx, dir, git := context.Background(), t.TempDir(), &fakeCommitGit{}
	copied := filepath.Join(dir, "repos", "Acme", "Widget.git")
	if err := os.MkdirAll(copied, 0o755); err != nil {
		t.Fatal(err)
	}
	c := NewCommitContainment(dir, git)
	for _, repo := range []string{"acme/other", "other/widget", "acme/..", "acme"} {
		if _, known := c.Contains(ctx, repo, "a", "b"); known || len(git.asked) != 0 {
			t.Errorf("%s: known %v, asked of %v", repo, known, git.asked)
		}
	}
	if _, known := c.Contains(ctx, "acme/widget", "a", "b"); known {
		t.Error("known of a copy that has not got both")
	}
	git.known = true
	for range 2 {
		if contains, known := c.Contains(ctx, "acme/widget", "a", "b"); !contains || !known {
			t.Errorf("%v, %v", contains, known)
		}
	}
	if len(git.asked) != 2 || git.asked[1] != copied {
		t.Errorf("asked of %v", git.asked)
	}
}
