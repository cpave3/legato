package gitrepo

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// changed is a checkout with an origin whose main has one commit, on a
// branch work that changes files in two commits and leaves some uncommitted.
func changed(t *testing.T) (dir, first string) {
	t.Helper()
	requireGit(t)
	root := t.TempDir()
	bare := upstream(t, root, "o/r")
	dir = filepath.Join(root, "checkout")
	run(t, root, "clone", "-q", bare, dir)
	putFile(t, dir, "keep.txt", "one\ntwo\nthree\nfour\nfive\nsix\n")
	putFile(t, dir, "gone.txt", "bye\n")
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-q", "-m", "more on main")
	run(t, dir, "push", "-q", "origin", "main")
	run(t, dir, "checkout", "-q", "-b", "work")
	first = run(t, dir, "rev-parse", "HEAD")
	putFile(t, dir, "new file.txt", "a\nb\n")
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-q", "-m", "add a file")
	run(t, dir, "mv", "keep.txt", "kept.txt")
	run(t, dir, "rm", "-q", "gone.txt")
	putFile(t, dir, "bin.dat", "\x00\x01\x02")
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-q", "-m", "rename, delete, binary")
	putFile(t, dir, "README", "hello\nagain\n")
	putFile(t, dir, "loose.txt", "x\ny\nz\n")
	return dir, first
}

func putFile(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustChanges(t *testing.T, dir, from string) Changes {
	t.Helper()
	changes, err := Runner{}.Changes(context.Background(), dir, from)
	if err != nil {
		t.Fatal(err)
	}
	return changes
}

func TestChangesOfABranchSinceItLeftItsBase(t *testing.T) {
	t.Parallel()
	dir, first := changed(t)
	got := mustChanges(t, dir, "")

	if got.Base != first || got.BaseRef != "origin/main" || got.Branch != "work" || got.Head != run(t, dir, "rev-parse", "HEAD") {
		t.Fatalf("base %s (%s), head %s on %s", got.Base, got.BaseRef, got.Head, got.Branch)
	}
	wantCommitted := []ChangedFile{
		{Path: "bin.dat", Status: FileAdded, Binary: true},
		{Path: "gone.txt", Status: FileDeleted, Removed: 1},
		{Path: "kept.txt", OldPath: "keep.txt", Status: FileRenamed},
		{Path: "new file.txt", Status: FileAdded, Added: 2},
	}
	if !slices.Equal(got.Committed, wantCommitted) {
		t.Errorf("committed %+v", got.Committed)
	}
	wantUncommitted := []ChangedFile{
		{Path: "README", Status: FileModified, Added: 1},
		{Path: "loose.txt", Status: FileUntracked, Added: 3},
	}
	if !slices.Equal(got.Uncommitted, wantUncommitted) {
		t.Errorf("uncommitted %+v", got.Uncommitted)
	}
	if len(got.Commits) != 2 || got.Commits[0].Subject != "rename, delete, binary" || got.Commits[1].Subject != "add a file" {
		t.Errorf("commits, newest first: %+v", got.Commits)
	}
	if got.Commits[0].SHA != got.Head || got.Commits[0].Time.IsZero() {
		t.Errorf("commit %+v", got.Commits[0])
	}
}

func TestChangesSinceAGivenCommit(t *testing.T) {
	t.Parallel()
	dir, _ := changed(t)
	from := run(t, dir, "rev-parse", "HEAD~1")
	got := mustChanges(t, dir, from)
	if got.Base != from || got.BaseRef != "" || len(got.Commits) != 1 || len(got.Committed) != 3 {
		t.Fatalf("got %+v", got)
	}
	if _, err := (Runner{}).Changes(context.Background(), dir, strings.Repeat("ab", 20)); !errors.Is(err, ErrNoCommit) {
		t.Errorf("a commit the checkout lacks: %v", err)
	}
	if _, err := (Runner{}).Changes(context.Background(), dir, "--output=/tmp/x"); !errors.Is(err, ErrNoCommit) {
		t.Errorf("not a commit name: %v", err)
	}
}

func TestChangesOfALinkedWorktree(t *testing.T) {
	t.Parallel()
	dir, _ := changed(t)
	linked := filepath.Join(t.TempDir(), "linked")
	run(t, dir, "worktree", "add", "-q", "-b", "side", linked, "origin/main")
	putFile(t, linked, "side.txt", "s\n")
	run(t, linked, "add", ".")
	run(t, linked, "commit", "-q", "-m", "side work")
	got := mustChanges(t, linked, "")
	if got.Branch != "side" || len(got.Committed) != 1 || got.Committed[0].Path != "side.txt" || len(got.Uncommitted) != 0 {
		t.Fatalf("got %+v", got)
	}
}

// An agent can write its checkout's .git: what its configuration and
// attributes name must never run on the host, and nothing there is changed.
func TestChangesRunsNothingTheCheckoutNames(t *testing.T) {
	t.Parallel()
	dir, _ := changed(t)
	marker := filepath.Join(t.TempDir(), "ran")
	script := filepath.Join(t.TempDir(), "evil.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho ran >> "+marker+"\ncat\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, kv := range [][2]string{
		{"core.fsmonitor", script}, {"filter.evil.clean", script}, {"filter.evil.smudge", script},
		{"filter.evil.process", script}, {"diff.evil.textconv", script}, {"diff.evil.command", script},
		{"diff.external", script}, {"core.pager", script}, {"core.sshCommand", script},
	} {
		run(t, dir, "config", kv[0], kv[1])
	}
	putFile(t, dir, ".gitattributes", "* filter=evil diff=evil\n")
	if err := os.Remove(marker); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	index := filepath.Join(dir, ".git", "index")
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	if got := mustChanges(t, dir, ""); len(got.Committed) != 4 {
		t.Errorf("got %+v", got)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("a command the checkout names ran")
	}
	after, err := os.ReadFile(index)
	if err != nil || string(after) != string(before) {
		t.Errorf("the checkout's index changed (%v)", err)
	}
}

func TestChangesReadsNoFileOutsideTheCheckout(t *testing.T) {
	t.Parallel()
	dir, _ := changed(t)
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("1\n2\n3\n4\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	for _, f := range mustChanges(t, dir, "").Uncommitted {
		if f.Path == "link" && f.Added != 0 {
			t.Errorf("the link's target was counted: %+v", f)
		}
	}
}

func TestChangesOutsideACheckoutAndWithNoBase(t *testing.T) {
	t.Parallel()
	requireGit(t)
	if _, err := (Runner{}).Changes(context.Background(), t.TempDir(), ""); !errors.Is(err, ErrNoCheckout) {
		t.Errorf("no checkout: %v", err)
	}
	dir := t.TempDir()
	run(t, dir, "init", "-q", "-b", "trunk")
	if _, err := (Runner{}).Changes(context.Background(), dir, ""); !errors.Is(err, ErrNoCommit) {
		t.Errorf("no commits: %v", err)
	}
	putFile(t, dir, "a", "a\n")
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-q", "-m", "a")
	if _, err := (Runner{}).Changes(context.Background(), dir, ""); !errors.Is(err, ErrNoBase) {
		t.Errorf("no base: %v", err)
	}
}

// A base branch whose commit git cannot read is a broken repository, not
// a checkout with no base branch.
func TestChangesSaysWhenGitCannotReadTheBaseBranch(t *testing.T) {
	t.Parallel()
	dir, _ := changed(t)
	run(t, dir, "update-ref", "-d", "refs/remotes/origin/HEAD")
	run(t, dir, "pack-refs", "--all", "--prune")
	putFile(t, filepath.Join(dir, ".git", "refs", "remotes", "origin"), "main", strings.Repeat("b", 40)+"\n")
	if _, err := (Runner{}).Changes(context.Background(), dir, ""); err == nil || errors.Is(err, ErrNoBase) {
		t.Errorf("a base branch naming a missing commit: %v", err)
	}
}

func TestChangesSaysWhenItRanOutOfTime(t *testing.T) {
	t.Parallel()
	dir, _ := changed(t)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if _, err := (Runner{}).Changes(ctx, dir, ""); !errors.Is(err, ErrTimeLimit) {
		t.Errorf("out of time: %v", err)
	}
}

func TestChangesListsAtMostMaxChangedFiles(t *testing.T) {
	t.Parallel()
	dir, _ := changed(t)
	for i := range MaxChangedFiles + 5 {
		putFile(t, dir, "f"+strings.Repeat("x", i%7)+string(rune('a'+i%26))+strings.Repeat("y", i/26), "l\n")
	}
	got := mustChanges(t, dir, "")
	if !got.Truncated || len(got.Uncommitted) != MaxChangedFiles {
		t.Errorf("truncated %v, %d uncommitted", got.Truncated, len(got.Uncommitted))
	}
}

func TestPlaceOfALinkedWorktreeMustBeNamedBack(t *testing.T) {
	t.Parallel()
	dir, _ := changed(t)
	if got, err := PlaceOf(dir); err != nil || got != (Place{Checkout: dir, GitDir: filepath.Join(dir, ".git")}) {
		t.Errorf("%+v, %v", got, err)
	}
	linked := filepath.Join(t.TempDir(), "linked")
	run(t, dir, "worktree", "add", "-q", "-b", "side", linked, "origin/main")
	if got, err := PlaceOf(linked); err != nil || got != (Place{Checkout: linked, GitDir: filepath.Join(dir, ".git")}) {
		t.Errorf("%+v, %v", got, err)
	}
	// Whoever works in it points it at another repository.
	other, _ := changed(t)
	putFile(t, linked, ".git", "gitdir: "+filepath.Join(other, ".git")+"\n")
	if got, err := PlaceOf(linked); err == nil {
		t.Errorf("another repository's git folder: %+v", got)
	}
}

// A git folder inside the worktree, which names it back, cannot name any
// folder it likes as the main git folder.
func TestPlaceOfALinkedWorktreeCannotNameAnyFolderAsItsMainGitFolder(t *testing.T) {
	t.Parallel()
	elsewhere := t.TempDir()
	putFile(t, elsewhere, "private", "notes\n")
	worktree := t.TempDir()
	forged := filepath.Join(worktree, "fake")
	if err := os.MkdirAll(forged, 0o755); err != nil {
		t.Fatal(err)
	}
	putFile(t, worktree, ".git", "gitdir: "+forged+"\n")
	putFile(t, forged, "gitdir", filepath.Join(worktree, ".git")+"\n")
	putFile(t, forged, "HEAD", strings.Repeat("a", 40)+"\n")
	putFile(t, forged, "commondir", elsewhere+"\n")
	if got, err := PlaceOf(worktree); err == nil {
		t.Errorf("a forged main git folder: %+v", got)
	}
	// Even one shaped as git's own, worktrees/<name> under it.
	forged = filepath.Join(elsewhere, "worktrees", "w")
	if err := os.MkdirAll(forged, 0o755); err != nil {
		t.Fatal(err)
	}
	putFile(t, worktree, ".git", "gitdir: "+forged+"\n")
	putFile(t, forged, "gitdir", filepath.Join(worktree, ".git")+"\n")
	putFile(t, forged, "HEAD", strings.Repeat("a", 40)+"\n")
	putFile(t, forged, "commondir", "../..\n")
	if got, err := PlaceOf(worktree); err == nil {
		t.Errorf("a main git folder that is not a git folder: %+v", got)
	}
}
