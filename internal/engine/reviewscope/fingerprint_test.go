package reviewscope

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// execGit runs git in one repository for the tests, without the operator's
// configuration.
type execGit struct{ dir string }

func (g execGit) Git(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", g.dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, stderr.String())
	}
	return out, nil
}

// testRepo is a git repository in a temporary folder.
type testRepo struct {
	t   *testing.T
	git execGit
}

func newTestRepo(t *testing.T) *testRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	r := &testRepo{t: t, git: execGit{dir: t.TempDir()}}
	r.run("init", "-q", "-b", "main")
	return r
}

func (r *testRepo) run(args ...string) string {
	r.t.Helper()
	out, err := r.git.Git(context.Background(), nil, args...)
	if err != nil {
		r.t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func (r *testRepo) write(path, content string, mode os.FileMode) {
	r.t.Helper()
	full := filepath.Join(r.git.dir, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), mode); err != nil {
		r.t.Fatal(err)
	}
	if err := os.Chmod(full, mode); err != nil {
		r.t.Fatal(err)
	}
}

func (r *testRepo) commit(msg string) string {
	r.t.Helper()
	r.run("add", "-A")
	r.run("commit", "-q", "--allow-empty", "-m", msg)
	return r.run("rev-parse", "HEAD")
}

func (r *testRepo) fingerprints(base, head string) map[string]FileFingerprint {
	r.t.Helper()
	got, err := Fingerprints(context.Background(), r.git, base, head)
	if err != nil {
		r.t.Fatal(err)
	}
	byPath := map[string]FileFingerprint{}
	for _, f := range got {
		if f.PatchID == "" {
			r.t.Fatalf("%s has no patch ID", f.Path)
		}
		byPath[f.Path] = f
	}
	return byPath
}

const sixLines = "one\ntwo\nthree\nfour\nfive\nsix\n"

// seed commits the base every case starts from.
func (r *testRepo) seed() string {
	r.write("edit.txt", sixLines, 0o644)
	r.write("run.sh", "echo hi\n", 0o644)
	r.write("old.txt", "kept as it was\n", 0o644)
	r.write("gone.txt", "gone soon\n", 0o644)
	r.write("blob.bin", "\x00\x01\x02\x03", 0o644)
	r.write("link.txt", "a file until it is a link\n", 0o644)
	return r.commit("base")
}

// symlink replaces path with a symbolic link to target.
func (r *testRepo) symlink(target, path string) {
	r.t.Helper()
	full := filepath.Join(r.git.dir, path)
	if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
		r.t.Fatal(err)
	}
	if err := os.Symlink(target, full); err != nil {
		r.t.Fatal(err)
	}
}

// branch makes a branch at base with change applied, and gives its head.
func (r *testRepo) branch(name, base string, change func(*testRepo)) string {
	r.t.Helper()
	r.run("checkout", "-q", "-b", name, base)
	change(r)
	return r.commit(name)
}

func TestFingerprintsGiveEachKindOfChangeItsOwnID(t *testing.T) {
	t.Parallel()
	r := newTestRepo(t)
	base := r.seed()
	head := r.branch("work", base, func(r *testRepo) {
		r.write("edit.txt", strings.Replace(sixLines, "three", "THREE", 1), 0o644)
		r.write("run.sh", "echo hi\n", 0o755)
		r.run("mv", "old.txt", "new.txt")
		r.run("rm", "-q", "gone.txt")
		r.write("blob.bin", "\x00\x01\x02\x04", 0o644)
		r.symlink("edit.txt", "link.txt")
		r.write("tab\tname.txt", "a name git quotes\n", 0o644)
	})
	got := r.fingerprints(base, head)

	tests := []struct {
		path, oldPath, status string
		binary                bool
	}{
		{"edit.txt", "", "M", false},
		{"run.sh", "", "M", false},
		{"new.txt", "old.txt", "R", false},
		{"gone.txt", "", "D", false},
		{"blob.bin", "", "M", true},
		{"link.txt", "", "T", false},
		{"tab\tname.txt", "", "A", false},
	}
	if len(got) != len(tests) {
		t.Fatalf("got %d files, want %d: %v", len(got), len(tests), got)
	}
	seen := map[string]string{}
	for _, tt := range tests {
		f, ok := got[tt.path]
		if !ok {
			t.Fatalf("%s is missing: %v", tt.path, got)
		}
		if f.OldPath != tt.oldPath || f.Status != tt.status || f.Binary != tt.binary {
			t.Errorf("%s = %+v; want old path %q, status %q, binary %v", tt.path, f, tt.oldPath, tt.status, tt.binary)
		}
		if other, dup := seen[f.PatchID]; dup {
			t.Errorf("%s and %s share the ID %s", tt.path, other, f.PatchID)
		}
		seen[f.PatchID] = tt.path
	}
}

// Each case is one change made twice: the IDs agree when want is "same".
func TestFingerprintsCoverModesPathsAndBinaryContent(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		path   string
		first  func(*testRepo)
		second func(*testRepo)
		same   bool
	}{
		{"the same edit", "edit.txt",
			func(r *testRepo) { r.write("edit.txt", strings.Replace(sixLines, "two", "TWO", 1), 0o644) },
			func(r *testRepo) { r.write("edit.txt", strings.Replace(sixLines, "two", "TWO", 1), 0o644) }, true},
		{"another edit", "edit.txt",
			func(r *testRepo) { r.write("edit.txt", strings.Replace(sixLines, "two", "TWO", 1), 0o644) },
			func(r *testRepo) { r.write("edit.txt", strings.Replace(sixLines, "two", "Two", 1), 0o644) }, false},
		{"an edit with a mode change", "edit.txt",
			func(r *testRepo) { r.write("edit.txt", strings.Replace(sixLines, "two", "TWO", 1), 0o644) },
			func(r *testRepo) { r.write("edit.txt", strings.Replace(sixLines, "two", "TWO", 1), 0o755) }, false},
		{"a rename to another name", "old.txt",
			func(r *testRepo) { r.run("mv", "old.txt", "a.txt") },
			func(r *testRepo) { r.run("mv", "old.txt", "b.txt") }, false},
		{"other binary content", "blob.bin",
			func(r *testRepo) { r.write("blob.bin", "\x00\x09", 0o644) },
			func(r *testRepo) { r.write("blob.bin", "\x00\x08", 0o644) }, false},
		{"the same type change", "link.txt",
			func(r *testRepo) { r.symlink("edit.txt", "link.txt") },
			func(r *testRepo) { r.symlink("edit.txt", "link.txt") }, true},
		{"a type change to another target", "link.txt",
			func(r *testRepo) { r.symlink("edit.txt", "link.txt") },
			func(r *testRepo) { r.symlink("run.sh", "link.txt") }, false},
		{"the same binary content", "blob.bin",
			func(r *testRepo) { r.write("blob.bin", "\x00\x09", 0o644) },
			func(r *testRepo) { r.write("blob.bin", "\x00\x09", 0o644) }, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := newTestRepo(t)
			base := r.seed()
			one := onlyFingerprint(t, r.fingerprints(base, r.branch("one", base, tt.first)))
			two := onlyFingerprint(t, r.fingerprints(base, r.branch("two", base, tt.second)))
			if (one.PatchID == two.PatchID) != tt.same {
				t.Fatalf("IDs %s and %s; want same=%v (%+v, %+v)", one.PatchID, two.PatchID, tt.same, one, two)
			}
		})
	}
}

func onlyFingerprint(t *testing.T, got map[string]FileFingerprint) FileFingerprint {
	t.Helper()
	if len(got) != 1 {
		t.Fatalf("got %d files, want 1: %v", len(got), got)
	}
	for _, f := range got {
		return f
	}
	panic("unreachable")
}

func TestARebaseOntoAMovedMainKeepsAnUnchangedFilesID(t *testing.T) {
	t.Parallel()
	r := newTestRepo(t)
	base := r.seed()
	head := r.branch("work", base, func(r *testRepo) {
		r.write("edit.txt", strings.Replace(sixLines, "five", "FIVE", 1), 0o644)
		r.write("run.sh", "echo bye\n", 0o644)
	})
	before := r.fingerprints(base, head)

	// main moves: a line above the branch's hunk, and the branch's other file.
	r.run("checkout", "-q", "main")
	r.write("edit.txt", "zero\n"+sixLines, 0o644)
	r.write("run.sh", "echo hello\n", 0o644)
	r.commit("main moves")
	r.run("checkout", "-q", "work")
	r.run("rebase", "-q", "-X", "theirs", "main")
	newBase := r.run("merge-base", "main", "work")
	after := r.fingerprints(newBase, r.run("rev-parse", "HEAD"))

	if before["edit.txt"].PatchID != after["edit.txt"].PatchID {
		t.Errorf("edit.txt's ID changed over the rebase: %s then %s", before["edit.txt"].PatchID, after["edit.txt"].PatchID)
	}
	if before["run.sh"].PatchID == after["run.sh"].PatchID {
		t.Errorf("run.sh's patch changed over the rebase but its ID did not")
	}
}

func TestFingerprintsAreTheSameForTheSamePins(t *testing.T) {
	t.Parallel()
	r := newTestRepo(t)
	base := r.seed()
	head := r.branch("work", base, func(r *testRepo) {
		r.write("edit.txt", "changed\n", 0o755)
		r.run("mv", "old.txt", "renamed.txt")
		r.write("blob.bin", "\x07", 0o644)
	})
	first, err := Fingerprints(context.Background(), r.git, base, head)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Fingerprints(context.Background(), r.git, base, head)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(first) != fmt.Sprint(second) {
		t.Fatalf("two runs differ:\n%v\n%v", first, second)
	}
	for i := 1; i < len(first); i++ {
		if first[i-1].Path >= first[i].Path {
			t.Fatalf("not sorted by path: %v", first)
		}
	}
}

func TestFingerprintsOfNoChangeAreNone(t *testing.T) {
	t.Parallel()
	r := newTestRepo(t)
	base := r.seed()
	got, err := Fingerprints(context.Background(), r.git, base, base)
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v; want none", got, err)
	}
}

func TestFingerprintsRefuseARunnerError(t *testing.T) {
	t.Parallel()
	r := newTestRepo(t)
	if _, err := Fingerprints(context.Background(), r.git, "nope", "HEAD"); err == nil {
		t.Fatal("no error for a base git does not know")
	}
}

// TestFingerprintsIgnoreTheRepositorysDiffSettings: diff settings in the
// clone's configuration (or the operator's) change the patch git prints,
// so the diffs pin them; a setting that changes between passes must not
// change every file's ID.
func TestFingerprintsIgnoreTheRepositorysDiffSettings(t *testing.T) {
	t.Parallel()
	r := newTestRepo(t)
	var lines []string
	for i := range 40 {
		lines = append(lines, fmt.Sprintf("line %d", i))
	}
	r.write("long.txt", strings.Join(lines, "\n")+"\n", 0o644)
	r.write("block.go", "func a() {\n\tx()\n}\n\nfunc b() {\n\ty()\n}\n", 0o644)
	base := r.commit("base")
	head := r.branch("work", base, func(r *testRepo) {
		edited := slices.Clone(lines)
		edited[5], edited[12], edited[30] = "FIVE", "TWELVE", "THIRTY"
		r.write("long.txt", strings.Join(edited, "\n")+"\n", 0o644)
		r.write("block.go", "func a() {\n\tx()\n}\n\nfunc c() {\n\tz()\n}\n\nfunc b() {\n\ty()\n}\n", 0o644)
	})
	plain := r.fingerprints(base, head)
	for _, kv := range [][2]string{{"diff.context", "9"}, {"diff.interHunkContext", "20"},
		{"diff.algorithm", "histogram"}, {"diff.indentHeuristic", "false"}} {
		r.run("config", kv[0], kv[1])
	}
	configured := r.fingerprints(base, head)
	for path, f := range plain {
		if configured[path].PatchID != f.PatchID {
			t.Errorf("%s: the repository's diff settings changed its ID", path)
		}
	}
}
