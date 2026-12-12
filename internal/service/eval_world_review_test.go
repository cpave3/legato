package service

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// reviewCache makes the fixture's repository cache real: a bare clone
// with main and two review branches, review/base and review/head, the
// head a commit ahead. f's job clones become real clones of it. work is
// a checkout that pushes to it.
func reviewCache(t *testing.T, f *evalWorldFixture) (work string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	work = t.TempDir()
	gitIn(t, work, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(work, "README"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, work, "add", "README")
	gitIn(t, work, "commit", "-q", "-m", "first")
	gitIn(t, work, "branch", "review/base")
	gitIn(t, work, "checkout", "-q", "-b", "review/head")
	gitIn(t, work, "commit", "-q", "--allow-empty", "-m", "the change")
	gitIn(t, work, "checkout", "-q", "main")
	f.repos.cache = filepath.Join(t.TempDir(), "widget.git")
	gitIn(t, work, "clone", "-q", "--bare", work, f.repos.cache)
	gitIn(t, work, "remote", "add", "cache", f.repos.cache)
	return work
}

func reviewCase(pushHead string) workflowengine.EvalCase {
	return workflowengine.EvalCase{Name: "review", Fixture: workflowengine.Fixture{Repo: "acme/widget", Ref: "main",
		Pulls:  []workflowengine.FixturePull{{Number: 7, Title: "Change", BaseRef: "review/base", HeadRef: "review/head"}},
		Pushes: []workflowengine.FixturePush{{AfterPass: 1, Pull: 7, HeadRef: pushHead}}}}
}

func TestAReviewFixturesWorldHasEveryRefItNames(t *testing.T) {
	t.Parallel()
	f := newEvalWorldFixture(t)
	work := reviewCache(t, f)
	world, err := f.worlds.Make(context.Background(), f.request(reviewCase("review/head")))
	if err != nil {
		t.Fatal(err)
	}
	base, head := gitOut(t, work, "rev-parse", "review/base"), gitOut(t, work, "rev-parse", "review/head")
	if world.Refs["review/base"] != base || world.Refs["review/head"] != head || len(world.Refs) != 2 {
		t.Fatalf("refs = %v, want review/base %s and review/head %s", world.Refs, base, head)
	}
	for ref, commit := range map[string]string{"origin/review/base": base, "origin/review/head": head} {
		if got := gitOut(t, world.Dir, "rev-parse", ref); got != commit {
			t.Fatalf("the clone's %s = %q, want %q", ref, got, commit)
		}
	}
}

func TestAReviewFixturesRefTheCacheLacksIsFetchedOnceThenCloneFailed(t *testing.T) {
	t.Parallel()
	f := newEvalWorldFixture(t)
	work := reviewCache(t, f)
	// A ref pushed after the cache's last fetch: the fetch brings it.
	gitIn(t, work, "branch", "review/second", "review/head")
	f.repos.onRefresh = func() { gitIn(t, work, "push", "-q", "cache", "review/second") }
	world, err := f.worlds.Make(context.Background(), f.request(reviewCase("review/second")))
	if err != nil {
		t.Fatal(err)
	}
	if f.repos.fetches != 1 || world.Refs["review/second"] == "" {
		t.Fatalf("%d fetches, refs %v", f.repos.fetches, world.Refs)
	}

	g := newEvalWorldFixture(t)
	reviewCache(t, g)
	_, err = g.worlds.Make(context.Background(), g.request(reviewCase("review/never")))
	var stepErr *WorkflowStepError
	if !errors.As(err, &stepErr) || stepErr.Code != WorkflowStepCloneFailed {
		t.Fatalf("err = %v, want clone_failed", err)
	}
	if g.repos.fetches != 1 {
		t.Fatalf("%d fetches, want 1", g.repos.fetches)
	}
	if clones, _ := g.db.LiveJobClonesOfExecution(context.Background(), "et-1"); len(clones) != 0 {
		t.Fatalf("the clone stays: %+v", clones)
	}
}

func TestAReviewFixturesPullRefsTheCacheLacksAreEachFetchedIntoIt(t *testing.T) {
	t.Parallel()
	f := newEvalWorldFixture(t)
	work := reviewCache(t, f)
	// A cache fetch brings branches and tags, never refs/pull/*: each is
	// fetched by name.
	f.repos.onFetchRef = func(ref string) { gitIn(t, work, "push", "-q", "cache", "review/head:"+ref) }
	c := reviewCase("refs/pull/8/head")
	c.Fixture.Pulls[0].HeadRef = "refs/pull/7/head"
	world, err := f.worlds.Make(context.Background(), f.request(c))
	if err != nil {
		t.Fatal(err)
	}
	head := gitOut(t, work, "rev-parse", "review/head")
	if world.Refs["refs/pull/7/head"] != head || world.Refs["refs/pull/8/head"] != head {
		t.Fatalf("refs = %v, want both pull refs at %s", world.Refs, head)
	}
	if len(f.repos.fetchedRefs) != 2 {
		t.Fatalf("fetched %v, want refs/pull/7/head and refs/pull/8/head", f.repos.fetchedRefs)
	}
}
