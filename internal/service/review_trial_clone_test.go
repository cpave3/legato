package service

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/sandbox"
	"github.com/cpave3/legato/internal/engine/store"
)

// A pure trial's reviewer works in its clone of the trial's world, in
// Legato's data folder; the reviewer is eval-marked, so it runs sandboxed.
// The sandbox admits its clone as the working directory, and no other
// trial's (LEG-1088).
func TestTheSandboxAdmitsATrialReviewersClone(t *testing.T) {
	t.Parallel()
	in := debianInput()
	scratch := "/home/me/.local/share/legato/eval-scratch"
	dir := trialReviewDir(scratch, "et-1", "wa-1")
	in.WorkDir, in.JobDir = dir, ""
	fs := debianFS()
	for _, d := range []string{scratch, dir, scratch + "/et-1", trialReviewDir(scratch, "et-2", "wa-1")} {
		fs[d] = "dir"
	}
	in.FS = fs
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := mounted(plan)[dir]; !ok || m.Kind != sandbox.ReadWrite {
		t.Fatalf("the reviewer's clone mount = %+v, %v", m, ok)
	}
	for _, other := range []string{scratch + "/et-1", trialReviewDir(scratch, "et-2", "wa-1")} {
		if _, ok := mounted(plan)[other]; ok {
			t.Fatalf("%s is mounted", other)
		}
	}
}

// The reviewer's clone does not borrow the world's objects: the sandbox
// shows the reviewer its clone and the repository cache, never the world.
// A world that borrows the cache's objects passes that on.
func TestATrialReviewersCloneBorrowsNothingFromTheWorld(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	ctx := context.Background()
	root := t.TempDir()
	cache := filepath.Join(root, "repos", "acme", "widget.git")
	world := filepath.Join(root, "jobs", "et-1", "widget")
	seed := filepath.Join(root, "seed")
	for _, args := range [][]string{
		{"init", "-q", "-b", "main", seed},
		{"-C", seed, "-c", "user.name=t", "-c", "user.email=t@e", "commit", "-q", "--allow-empty", "-m", "one"},
		{"clone", "-q", "--bare", seed, cache},
		{"clone", "-q", "--shared", cache, world},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	scratch := filepath.Join(root, EvalScratchFolder)
	clones := trialReviewClones{fixture: &trialFixture{trial: store.EvalTrial{ID: "et-1"}, dir: world}, git: GitReviewCheckout{}, scratch: scratch}
	clone, err := clones.JobClone(ctx, JobCloneRequest{ExecutionID: "wa-1", TaskID: "t1", Repo: "eval.wr-1/widget"})
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(clone.Path) != scratch {
		t.Fatalf("the clone %s is not a folder of %s", clone.Path, scratch)
	}
	alternates, err := os.ReadFile(filepath.Join(clone.Path, ".git", "objects", "info", "alternates"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, line := range strings.Fields(string(alternates)) {
		if !insideFolder(filepath.Join(root, "repos"), filepath.Clean(line)) {
			t.Fatalf("the clone borrows objects from %s", line)
		}
	}
	if out, err := exec.Command("git", "-C", clone.Path, "rev-parse", "--verify", "refs/remotes/origin/main").CombinedOutput(); err != nil {
		t.Fatalf("the clone has no origin/main: %v: %s", err, out)
	}
	if err := removeTrialClone(scratch, clone.Path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(clone.Path); !os.IsNotExist(err) {
		t.Fatalf("the clone stays: %v", err)
	}
}
