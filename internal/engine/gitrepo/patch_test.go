package gitrepo

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The patch of a checkout since a commit holds what was committed, what
// was not and the untracked files, and changes nothing in the checkout.
func TestPatchHoldsCommittedUncommittedAndUntrackedChanges(t *testing.T) {
	t.Parallel()
	dir, first := changed(t)
	index, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	patch, truncated, err := Runner{}.Patch(context.Background(), dir, first, 1<<20)
	if err != nil || truncated {
		t.Fatalf("truncated %v, %v", truncated, err)
	}
	for _, want := range []string{
		"diff --git a/new file.txt b/new file.txt", "+a\n+b\n",
		"diff --git a/gone.txt b/gone.txt", "-bye",
		"diff --git a/README b/README", "+again",
		"diff --git a/loose.txt b/loose.txt", "+x\n+y\n+z\n",
	} {
		if !strings.Contains(patch, want) {
			t.Errorf("the patch lacks %q:\n%s", want, patch)
		}
	}
	after, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil || string(after) != string(index) {
		t.Errorf("the checkout's index changed: %v", err)
	}
	if status := run(t, dir, "status", "--porcelain"); !strings.Contains(status, "?? loose.txt") {
		t.Errorf("loose.txt is no longer untracked: %s", status)
	}
}

func TestAPatchOverItsLimitIsCut(t *testing.T) {
	t.Parallel()
	dir, first := changed(t)
	patch, truncated, err := Runner{}.Patch(context.Background(), dir, first, 64)
	if err != nil || !truncated || len(patch) != 64 {
		t.Fatalf("%d bytes, truncated %v, %v", len(patch), truncated, err)
	}
}
