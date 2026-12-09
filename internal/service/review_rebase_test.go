package service

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// rebaseRepo is a git repository for the rebase comparison: main with a
// file, and helpers to commit and rebase.
type rebaseRepo struct {
	t   *testing.T
	dir string
}

func newRebaseRepo(t *testing.T) rebaseRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	r := rebaseRepo{t: t, dir: t.TempDir()}
	r.git("init", "-q", "-b", "main")
	r.write("app.go", "package app\n\nfunc One() int { return 1 }\n\nfunc Two() int { return 2 }\n")
	r.commit("base")
	return r
}

func (r rebaseRepo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", r.dir, "-c", "user.name=a", "-c", "user.email=a@b", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "HOME="+r.t.TempDir(), "GIT_EDITOR=true")
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r rebaseRepo) write(path, content string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, path), []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// commit commits everything and returns the commit.
func (r rebaseRepo) commit(message string) string {
	r.t.Helper()
	r.git("add", "-A")
	r.git("commit", "-q", "-m", message)
	return r.git("rev-parse", "HEAD")
}

func (r rebaseRepo) compare(q RebaseQuery) RebaseComparison {
	r.t.Helper()
	got, err := GitReviewCheckout{}.Rebased(context.Background(), r.dir, q)
	if err != nil {
		r.t.Fatal(err)
	}
	return got
}

func TestARebaseOntoANewerBaseWithNoConflictIsRebaseOnly(t *testing.T) {
	t.Parallel()
	r := newRebaseRepo(t)
	r.git("checkout", "-q", "-b", "feat")
	r.write("one.go", "package app\n\nfunc Three() int { return 3 }\n")
	r.commit("three")
	r.write("two.go", "package app\n\nfunc Four() int { return 4 }\n")
	old := r.commit("four")

	r.git("checkout", "-q", "main")
	r.write("other.go", "package app\n\nfunc Five() int { return 5 }\n")
	base := r.commit("main moves on")
	r.git("checkout", "-q", "feat")
	r.git("rebase", "-q", "main")
	now := r.git("rev-parse", "HEAD")
	if now == old {
		t.Fatal("the rebase moved nothing")
	}

	got := r.compare(RebaseQuery{OldHead: old, NewHead: now, Base: base})
	if !got.Same || got.Why != "range-diff empty" {
		t.Fatalf("comparison %+v; want rebase only", got)
	}
	// main moving on again after the rebase changes nothing.
	r.git("checkout", "-q", "main")
	r.write("later.go", "package app\n")
	later := r.commit("main moves on again")
	if got := r.compare(RebaseQuery{OldHead: old, NewHead: now, Base: later}); !got.Same {
		t.Fatalf("with a newer base: %+v", got)
	}
}

func TestARebaseThatResolvesAConflictIsNotRebaseOnly(t *testing.T) {
	t.Parallel()
	r := newRebaseRepo(t)
	r.git("checkout", "-q", "-b", "feat")
	r.write("app.go", "package app\n\nfunc One() int { return 10 }\n\nfunc Two() int { return 2 }\n")
	old := r.commit("ten")

	r.git("checkout", "-q", "main")
	r.write("app.go", "package app\n\nfunc One() int { return 100 }\n\nfunc Two() int { return 2 }\n")
	base := r.commit("hundred")
	// The author resolves the conflict: the same change, made on the new
	// line.
	r.git("checkout", "-q", "-b", "feat-2", base)
	r.write("app.go", "package app\n\nfunc One() int { return 1000 }\n\nfunc Two() int { return 2 }\n")
	now := r.commit("ten")

	got := r.compare(RebaseQuery{OldHead: old, NewHead: now, Base: base})
	if got.Same {
		t.Fatalf("comparison %+v; want a changed patch", got)
	}
	if !strings.Contains(got.Why, "1 of 1") || !strings.Contains(got.RangeDiff, "return 1000") {
		t.Fatalf("comparison %+v; want the changed patch named and the range-diff", got)
	}
}

func TestACommitAddedOrInsertedIsNotRebaseOnly(t *testing.T) {
	t.Parallel()
	r := newRebaseRepo(t)
	r.git("checkout", "-q", "-b", "feat")
	r.write("one.go", "package app\n\nfunc Three() int { return 3 }\n")
	old := r.commit("three")
	base := r.git("rev-parse", "main")

	r.write("two.go", "package app\n\nfunc Four() int { return 4 }\n")
	added := r.commit("four")
	if got := r.compare(RebaseQuery{OldHead: old, NewHead: added, Base: base}); got.Same || !strings.Contains(got.Why, "1 commit before and 2 after") {
		t.Fatalf("a commit on top: %+v", got)
	}

	// A commit inserted below the old one, then the old one again.
	r.git("checkout", "-q", "-b", "feat-2", base)
	r.write("zero.go", "package app\n")
	r.commit("inserted")
	r.git("cherry-pick", old)
	inserted := r.git("rev-parse", "HEAD")
	if got := r.compare(RebaseQuery{OldHead: old, NewHead: inserted, Base: base}); got.Same {
		t.Fatalf("a commit inserted below: %+v", got)
	}
}

func TestARestackedTopLayerIsJudgedByItsOwnPatches(t *testing.T) {
	t.Parallel()
	r := newRebaseRepo(t)
	r.git("checkout", "-q", "-b", "lower")
	r.write("one.go", "package app\n\nfunc Three() int { return 3 }\n")
	lowerOld := r.commit("lower")
	r.git("checkout", "-q", "-b", "top")
	r.write("two.go", "package app\n\nfunc Four() int { return 4 }\n")
	topOld := r.commit("top")

	// main moves on, the lower layer is rebased onto it, the top restacked.
	r.git("checkout", "-q", "main")
	r.write("other.go", "package app\n")
	r.commit("main moves on")
	r.git("checkout", "-q", "lower")
	r.git("rebase", "-q", "main")
	lowerNew := r.git("rev-parse", "HEAD")
	r.git("checkout", "-q", "top")
	r.git("rebase", "-q", "--onto", "lower", lowerOld)
	topNew := r.git("rev-parse", "HEAD")

	if got := r.compare(RebaseQuery{OldHead: topOld, NewHead: topNew, Base: lowerNew, OldBase: lowerOld}); !got.Same {
		t.Fatalf("the top layer: %+v; want rebase only", got)
	}
	// Without the lower layer's old head, the top's old range holds the
	// lower layer's old commit too: not the same.
	if got := r.compare(RebaseQuery{OldHead: topOld, NewHead: topNew, Base: lowerNew}); got.Same {
		t.Fatalf("judged without its old base: %+v", got)
	}
}

func TestARebaseComparisonNeedsEveryCommit(t *testing.T) {
	t.Parallel()
	r := newRebaseRepo(t)
	head := r.git("rev-parse", "HEAD")
	_, err := GitReviewCheckout{}.Rebased(context.Background(), r.dir, RebaseQuery{OldHead: head, NewHead: head, Base: strings.Repeat("a", 40)})
	if err == nil {
		t.Fatal("a base not in the checkout was compared")
	}
}
