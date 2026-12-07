package gitrepo

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// A folder of files committed once (an eval's files fixture, LEG-926): one
// commit holding every file, the same commit whenever the files are.
func TestInitCommitMakesOneCommitThatIsTheSameForTheSameFiles(t *testing.T) {
	t.Parallel()
	git := requireGit(t)
	r := Runner{Git: git}
	commitOf := func() (string, string) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
			t.Fatal(err)
		}
		for name, body := range map[string]string{"README.md": "hello\n", "src/main.go": "package main\n"} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		commit, err := r.InitCommit(context.Background(), dir, "eval fixture")
		if err != nil {
			t.Fatal(err)
		}
		return dir, commit
	}
	dir, first := commitOf()
	_, second := commitOf()
	if first == "" || first != second {
		t.Fatalf("commits %q and %q", first, second)
	}
	if got := run(t, dir, "rev-list", "--count", "HEAD"); got != "1" {
		t.Fatalf("%s commits", got)
	}
	if got := run(t, dir, "ls-tree", "-r", "--name-only", "HEAD"); got != "README.md\nsrc/main.go" {
		t.Fatalf("files %q", got)
	}
	if got := run(t, dir, "status", "--porcelain"); got != "" {
		t.Fatalf("left uncommitted: %q", got)
	}
	branch, commit, err := Head(dir)
	if err != nil || branch != "main" || commit != first {
		t.Fatalf("head %q %q %v", branch, commit, err)
	}
}
