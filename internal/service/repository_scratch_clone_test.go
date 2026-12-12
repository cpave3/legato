package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

// f-90eb92f1: a scratch clone left by a process that died mid-preview is
// removed by the sweep once it is older than any preview takes; a newer
// one, which a preview may still be using, and other folders are kept.
func TestSweepRemovesScratchClonesLeftByADeadPreview(t *testing.T) {
	t.Parallel()
	gh := newRepoUpstream(t, "acme/widget")
	f := newRepoFixture(t, fakeTokens{gh: gh, proxy: true}, gh)
	root := filepath.Join(f.data, "scratch-clones")
	folder := func(name string, age time.Duration) string {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Join(dir, "widget"), 0o700); err != nil {
			t.Fatal(err)
		}
		at := f.now.Add(-age)
		if err := os.Chtimes(dir, at, at); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	stale := folder("clone-1", scratchCloneMaxAge+time.Minute)
	fresh := folder("clone-2", scratchCloneMaxAge-time.Minute)
	other := folder("keep-me", 48*time.Hour)

	if err := f.svc.SweepJobClones(context.Background()); err != nil {
		t.Fatal(err)
	}
	if exists(stale) {
		t.Fatal("a scratch clone older than any preview is still there")
	}
	if !exists(fresh) || !exists(other) {
		t.Fatal("the sweep removed a fresh scratch clone or a folder that is not one")
	}
}
