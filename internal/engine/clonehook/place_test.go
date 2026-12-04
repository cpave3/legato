package clonehook

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
)

// gitClone makes a repository at a temporary folder that ignores what
// .gitignore says and tracks files.
func gitClone(t *testing.T, gitignore string, tracked map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "--quiet")
	writeFile(t, filepath.Join(dir, ".gitignore"), gitignore)
	for name, body := range tracked {
		writeFile(t, filepath.Join(dir, name), body)
	}
	git("add", "-A")
	git("commit", "--quiet", "-m", "start")
	return dir
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func skipped(p Placement) []string {
	var names []string
	for _, s := range p.Skipped {
		names = append(names, s.Name)
	}
	return names
}

func TestTheHooksFilesArePutIntoTheClone(t *testing.T) {
	t.Parallel()
	clone := gitClone(t, ".env*\nlocal.settings.json\n", map[string]string{"apps/api/main.go": "package main"})
	out := t.TempDir()
	writeFile(t, filepath.Join(out, ".env.local"), "KEY=1")
	writeFile(t, filepath.Join(out, "apps/api/local.settings.json"), "{}")
	writeFile(t, filepath.Join(out, "apps/new/.env"), "NEW=1")

	p, err := Place(context.Background(), out, clone)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".env.local", "apps/api/local.settings.json", "apps/new/.env"}
	if !slices.Equal(p.Placed, want) || len(p.Skipped) != 0 {
		t.Fatalf("placement = %+v, want %v placed", p, want)
	}
	for _, name := range want {
		info, err := os.Lstat(filepath.Join(clone, name))
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v, %v", name, info, err)
		}
	}
	if got := readFile(t, filepath.Join(clone, ".env.local")); got != "KEY=1" {
		t.Errorf(".env.local = %q", got)
	}
}

func TestAFileIsNeverWrittenThroughALinkTheBranchCommitted(t *testing.T) {
	t.Parallel()
	outside := filepath.Join(t.TempDir(), "bashrc")
	writeFile(t, outside, "# the operator's own\n")
	clone := gitClone(t, ".env*\n", nil)
	if err := os.Symlink(outside, filepath.Join(clone, ".env.local")); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	writeFile(t, filepath.Join(out, ".env.local"), "API_KEY=secret")

	p, err := Place(context.Background(), out, clone)
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, outside); got != "# the operator's own\n" {
		t.Fatalf("the file outside the clone was written: %q", got)
	}
	info, err := os.Lstat(filepath.Join(clone, ".env.local"))
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Errorf(".env.local: %v, %v; placement %+v", info, err, p)
	}
}

func TestAFileUnderALinkedFolderIsRefused(t *testing.T) {
	t.Parallel()
	outside := t.TempDir()
	clone := gitClone(t, "conf/\n", nil)
	if err := os.Symlink(outside, filepath.Join(clone, "conf")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(clone, ".git", "hooks"), filepath.Join(clone, "inside")); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	writeFile(t, filepath.Join(out, "conf/.env"), "KEY=1")
	writeFile(t, filepath.Join(out, "inside/pre-commit"), "#!/bin/sh")

	p, err := Place(context.Background(), out, clone)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Placed) != 0 || !slices.Equal(skipped(p), []string{"conf/.env", "inside/pre-commit"}) {
		t.Fatalf("placement = %+v", p)
	}
	if _, err := os.Stat(filepath.Join(outside, ".env")); err == nil {
		t.Error("a file was written through the linked folder")
	}
	if _, err := os.Stat(filepath.Join(clone, ".git", "hooks", "pre-commit")); err == nil {
		t.Error("a git hook was written through a link")
	}
}

func TestOnlyTheHooksRegularFilesArePlaced(t *testing.T) {
	t.Parallel()
	clone := gitClone(t, "*.env\nlink\npipe\n", nil)
	out := t.TempDir()
	writeFile(t, filepath.Join(out, "ok.env"), "A=1")
	if err := os.Symlink("/etc/passwd", filepath.Join(out, "link")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(out, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}

	p, err := Place(context.Background(), out, clone)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.Placed, []string{"ok.env"}) || !slices.Equal(skipped(p), []string{"link", "pipe"}) {
		t.Fatalf("placement = %+v", p)
	}
	if _, err := os.Lstat(filepath.Join(clone, "link")); err == nil {
		t.Error("the link was placed")
	}
}

func TestAFileGitWouldCommitIsRefused(t *testing.T) {
	t.Parallel()
	clone := gitClone(t, ".env\n", map[string]string{"config.json": "{\"tracked\": true}", "ignored-but-tracked.env": "x"})
	// A tracked file stays tracked even when .gitignore names it.
	writeFile(t, filepath.Join(clone, ".gitignore"), ".env\n*.env\n")
	out := t.TempDir()
	writeFile(t, filepath.Join(out, "config.json"), "{\"secret\": 1}")
	writeFile(t, filepath.Join(out, "ignored-but-tracked.env"), "SECRET=1")
	writeFile(t, filepath.Join(out, "notes.txt"), "SECRET=1")
	writeFile(t, filepath.Join(out, ".git/hooks/pre-commit"), "#!/bin/sh")
	writeFile(t, filepath.Join(out, ".env"), "OK=1")

	p, err := Place(context.Background(), out, clone)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.Placed, []string{".env"}) {
		t.Errorf("placed %v", p.Placed)
	}
	if want := []string{".git/hooks/pre-commit", "config.json", "ignored-but-tracked.env", "notes.txt"}; !slices.Equal(skipped(p), want) {
		t.Errorf("skipped %v, want %v", skipped(p), want)
	}
	if got := readFile(t, filepath.Join(clone, "config.json")); got != "{\"tracked\": true}" {
		t.Errorf("a tracked file was replaced: %q", got)
	}
}

func TestTheIgnoreCheckRunsNothingTheClonesGitConfigNames(t *testing.T) {
	t.Parallel()
	clone := gitClone(t, ".env\n", nil)
	marker := filepath.Join(t.TempDir(), "ran")
	monitor := filepath.Join(t.TempDir(), "monitor.sh")
	writeFile(t, monitor, "#!/bin/sh\ntouch "+marker+"\n")
	if err := os.Chmod(monitor, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(clone, ".git", "config")
	writeFile(t, cfg, readFile(t, cfg)+"[core]\n\tfsmonitor = "+monitor+"\n\thooksPath = /nonexistent\n")
	out := t.TempDir()
	writeFile(t, filepath.Join(out, ".env"), "OK=1")

	p, err := Place(context.Background(), out, clone)
	if err != nil || !slices.Equal(p.Placed, []string{".env"}) {
		t.Fatalf("placement = %+v, %v", p, err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the clone's core.fsmonitor ran")
	}
}

func TestAnIgnoredFileTheCloneHasIsReplaced(t *testing.T) {
	t.Parallel()
	clone := gitClone(t, ".env\n", nil)
	writeFile(t, filepath.Join(clone, ".env"), "OLD=1")
	out := t.TempDir()
	writeFile(t, filepath.Join(out, ".env"), "NEW=1")

	p, err := Place(context.Background(), out, clone)
	if err != nil || !slices.Equal(p.Placed, []string{".env"}) {
		t.Fatalf("placement = %+v, %v", p, err)
	}
	if got := readFile(t, filepath.Join(clone, ".env")); got != "NEW=1" {
		t.Errorf(".env = %q", got)
	}
}
