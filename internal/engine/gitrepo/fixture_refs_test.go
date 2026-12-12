package gitrepo

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// fixtureCache is a cache (a bare clone) whose repository has, besides
// main and feature/x, a branch review/head a commit ahead of main, a tag
// v1 and a pull request's head ref, all made after the job clone was.
func fixtureCache(t *testing.T) (string, string) {
	t.Helper()
	c := cache(t)
	clone := filepath.Join(t.TempDir(), "widget")
	if _, err := (Runner{}).CloneJob(context.Background(), JobClone{Cache: c, Origin: "https://github.com/acme/widget.git", Dest: clone, NewBranch: "legato-eval/et-1"}); err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	run(t, work, "clone", "-q", c, ".")
	run(t, work, "checkout", "-q", "-b", "review/head")
	run(t, work, "commit", "-q", "--allow-empty", "-m", "second")
	run(t, work, "push", "-q", "origin", "review/head", "HEAD:refs/pull/7/head")
	run(t, work, "tag", "v1")
	run(t, work, "push", "-q", "origin", "v1")
	return c, clone
}

func TestFetchRefsGivesTheCloneEveryRefTheCacheHas(t *testing.T) {
	t.Parallel()
	cache, clone := fixtureCache(t)
	main := run(t, cache, "rev-parse", "refs/heads/main")
	head := run(t, cache, "rev-parse", "refs/heads/review/head")
	got, err := Runner{}.FetchRefs(context.Background(), clone, cache, []string{"main", "review/head", "v1", "refs/pull/7/head", main})
	if err != nil {
		t.Fatalf("FetchRefs: %v", err)
	}
	want := map[string]string{"main": main, "review/head": head, "v1": head, "refs/pull/7/head": head, main: main}
	for ref, commit := range want {
		if got[ref] != commit {
			t.Fatalf("%s = %q, want %q (all: %v)", ref, got[ref], commit, got)
		}
	}
	// The clone has them by name: a branch as origin's, anything else as itself.
	for ref, name := range map[string]string{"review/head": "refs/remotes/origin/review/head", "v1": "refs/tags/v1", "refs/pull/7/head": "refs/pull/7/head"} {
		if c := run(t, clone, "rev-parse", name+"^{commit}"); c != head {
			t.Fatalf("%s in the clone = %q, want %q", ref, c, head)
		}
	}
}

func TestFetchRefsNamesARefTheCacheLacks(t *testing.T) {
	t.Parallel()
	cache, clone := fixtureCache(t)
	_, err := Runner{}.FetchRefs(context.Background(), clone, cache, []string{"main", "no/such"})
	var missing *MissingRefError
	if !errors.As(err, &missing) || missing.Ref != "no/such" {
		t.Fatalf("err = %v, want the missing ref no/such", err)
	}
}

func TestFetchRefsRefusesARefThatIsAnOption(t *testing.T) {
	t.Parallel()
	cache, clone := fixtureCache(t)
	if _, err := (Runner{}).FetchRefs(context.Background(), clone, cache, []string{"--upload-pack=touch /tmp/x"}); err == nil {
		t.Fatal("an option was taken as a ref")
	}
}

// Not parallel: it changes the working directory.
func TestFetchRefsTakesACacheRelativeToTheWorkingDirectory(t *testing.T) {
	cache, clone := fixtureCache(t)
	t.Chdir(filepath.Dir(cache))
	got, err := Runner{}.FetchRefs(context.Background(), clone, filepath.Base(cache), []string{"review/head"})
	if err != nil {
		t.Fatalf("FetchRefs: %v", err)
	}
	if want := run(t, cache, "rev-parse", "refs/heads/review/head"); got["review/head"] != want {
		t.Fatalf("review/head = %q, want %q", got["review/head"], want)
	}
}
