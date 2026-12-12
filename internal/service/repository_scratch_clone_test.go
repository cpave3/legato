package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// LEG-1078: the scope preview of a first pass reviews from a throwaway
// clone that nothing records and that is removed afterwards.
func TestAScratchCloneHasAPullRequestsHeadIsNotRecordedAndIsRemoved(t *testing.T) {
	t.Parallel()
	gh := newRepoUpstream(t, "acme/widget")
	f := newRepoFixture(t, fakeTokens{gh: gh, proxy: true}, gh)
	ctx := context.Background()
	head := gh.push(t, "acme/widget", "feature/x")
	gitIn(t, "", "--git-dir", filepath.Join(gh.root, "acme/widget.git"), "update-ref", "refs/pull/7/head", head)
	if err := f.svc.PullHead(ctx, "acme/widget", 7); err != nil {
		t.Fatal(err)
	}

	dir, remove, err := f.svc.ScratchClone(ctx, "acme/widget")
	if err != nil {
		t.Fatalf("ScratchClone: %v", err)
	}
	if filepath.Base(dir) != "widget" {
		t.Fatalf("dir = %s", dir)
	}
	// Under the data folder, not the system's temporary folder: a large
	// checkout lands where Legato's own copies are (f-209658c8).
	if rel, err := filepath.Rel(filepath.Join(f.data, "scratch-clones"), dir); err != nil || strings.HasPrefix(rel, "..") {
		t.Fatalf("dir = %s; want it under %s", dir, filepath.Join(f.data, "scratch-clones"))
	}
	if err := (GitReviewCheckout{}).Reset(ctx, dir, "feature/x", head); err != nil {
		t.Fatalf("checking out the pull request's head: %v", err)
	}
	if got := gitIn(t, dir, "rev-parse", "HEAD"); got != head {
		t.Fatalf("HEAD = %s, want %s", got, head)
	}
	if got := gitIn(t, dir, "config", "--get", "remote.origin.pushurl"); got != JobClonePushPlaceholder {
		t.Fatalf("pushes go to %q", got)
	}
	if _, err := f.store.JobCloneByPath(ctx, dir); err == nil {
		t.Fatal("the scratch clone was recorded as a job clone")
	}
	if entries, _ := os.ReadDir(filepath.Join(f.data, "jobs")); len(entries) != 0 {
		t.Fatalf("jobs = %v", entries)
	}
	remove()
	if _, err := os.Stat(filepath.Dir(dir)); !os.IsNotExist(err) {
		t.Fatalf("the scratch clone's folder is left: %v", err)
	}
}
