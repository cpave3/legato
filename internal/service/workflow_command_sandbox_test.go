package service

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// In the real sandbox a command writes its checkout and its out folder,
// which the host gets back, finds the operator's toolchains on its PATH,
// and has no network but its own loopback.
func TestACommandRunsInTheSandboxWithItsOutFolderAndNoNetwork(t *testing.T) {
	backend := withBwrap(t)
	t.Parallel()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "analyse"), []byte("#!/bin/sh\necho analysed \"$1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "work")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	box := PluginSandbox{Backend: backend, Base: SandboxPlanInput{Home: home, DataDir: filepath.Join(root, "data"), ScratchDir: filepath.Join(root, "scratch")}}
	script := `analyse . > "$LEGATO_STEP_OUT/report.md"
echo written > here.txt
echo "$LEGATO_REPO"
tail -n +3 /proc/net/dev | cut -d: -f1 | tr -d ' \n'`
	result, err := box.RunCommand(t.Context(), SandboxedCommand{Dir: dir, Script: script, Env: map[string]string{"LEGATO_REPO": "acme/app"}, Timeout: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(filepath.Dir(result.OutDir))
	report, err := os.ReadFile(filepath.Join(result.OutDir, "report.md"))
	if err != nil || string(report) != "analysed .\n" {
		t.Fatalf("report = %q, %v; stderr %s", report, err, result.Stderr)
	}
	if written, err := os.ReadFile(filepath.Join(dir, "here.txt")); err != nil || string(written) != "written\n" {
		t.Fatalf("checkout file = %q, %v", written, err)
	}
	lines := strings.Split(strings.TrimSpace(result.Stdout), "\n")
	if len(lines) != 2 || lines[0] != "acme/app" || strings.TrimSpace(lines[1]) != "lo" {
		t.Fatalf("stdout = %q, stderr %q", result.Stdout, result.Stderr)
	}
	if entries, _ := os.ReadDir(filepath.Join(root, "scratch")); len(entries) != 1 {
		t.Fatalf("scratch holds %d entries, want only the kept out folder", len(entries))
	}
}

// A read-only folder stays as it was.
func TestACommandCannotWriteAReadOnlyFolder(t *testing.T) {
	backend := withBwrap(t)
	t.Parallel()
	root := t.TempDir()
	dir := filepath.Join(root, "work")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	box := PluginSandbox{Backend: backend, Base: SandboxPlanInput{Home: filepath.Join(root, "home"), DataDir: filepath.Join(root, "data"), ScratchDir: filepath.Join(root, "scratch")}}
	result, err := box.RunCommand(t.Context(), SandboxedCommand{Dir: dir, ReadOnly: true, Script: "touch here.txt", Timeout: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(filepath.Dir(result.OutDir))
	if result.ExitCode == 0 {
		t.Fatal("touch succeeded in a read-only folder")
	}
	if _, err := os.Stat(filepath.Join(dir, "here.txt")); !os.IsNotExist(err) {
		t.Fatalf("file written: %v", err)
	}
}

// In a job clone that borrows the cache's objects, git reads its history
// and its base branch: what a command over a pull request does.
func TestACommandReadsGitInAJobCloneThatBorrowsTheCache(t *testing.T) {
	backend := withBwrap(t)
	t.Parallel()
	root := t.TempDir()
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "init.defaultBranch=main"}, args...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	source := filepath.Join(root, "source")
	if err := os.MkdirAll(source, 0o755); err != nil {
		t.Fatal(err)
	}
	git(source, "init", "-q")
	git(source, "commit", "-q", "--allow-empty", "-m", "base")
	git(source, "checkout", "-q", "-b", "topic")
	git(source, "commit", "-q", "--allow-empty", "-m", "change")
	data := filepath.Join(root, "data")
	cache := filepath.Join(data, "repos", "acme", "app.git")
	git(root, "clone", "-q", "--bare", source, cache)
	clone := filepath.Join(data, "jobs", "wa-1", "app")
	git(root, "clone", "-q", "--no-checkout", "--reference", cache, "file://"+cache, clone)
	git(clone, "checkout", "-q", "--detach", "topic")
	base := git(source, "rev-parse", "main")
	box := PluginSandbox{Backend: backend, Base: SandboxPlanInput{Home: filepath.Join(root, "home"), DataDir: data, ScratchDir: filepath.Join(root, "scratch")}}
	result, err := box.RunCommand(t.Context(), SandboxedCommand{Dir: clone, JobDir: clone, RepoCache: cache, Env: map[string]string{"LEGATO_PR_BASE": "main"},
		Script: `git log --format=%s -1 && git merge-base HEAD "origin/$LEGATO_PR_BASE"`, Timeout: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(filepath.Dir(result.OutDir))
	if result.ExitCode != 0 || result.Stdout != "change\n"+base+"\n" {
		t.Fatalf("exit %d, stdout %q, stderr %q", result.ExitCode, result.Stdout, result.Stderr)
	}
}
