package clonehook

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func runOptions(t *testing.T) Options {
	t.Helper()
	dir := t.TempDir()
	return Options{
		OutDir:  filepath.Join(dir, "out"),
		LogPath: filepath.Join(dir, "hook.log"),
		Env:     []string{"PATH=" + os.Getenv("PATH"), "LEGATO_REPO=acme/widget"},
		Timeout: time.Minute,
	}
}

func TestTheHookRunsInItsEmptyOutFolderWithTheEnvironmentItIsGiven(t *testing.T) {
	t.Parallel()
	opt := runOptions(t)
	opt.Env = append(opt.Env, "YG_PRIMARY=/should/not/appear")
	res, err := Run(context.Background(), `listed=$(ls -A); pwd > where; echo "$listed" > listed; echo "$LEGATO_REPO" > repo; echo "$LEGATO_HOOK_OUT" > out`, opt)
	if err != nil || res.ExitCode != 0 || res.TimedOut {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(opt.OutDir, name))
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(data))
	}
	if got, _ := filepath.EvalSymlinks(read("where")); got != mustEval(t, opt.OutDir) {
		t.Errorf("ran in %q, want %q", got, opt.OutDir)
	}
	if got := read("listed"); got != "" {
		t.Errorf("the out folder was not empty: %q", got)
	}
	if got := read("repo"); got != "acme/widget" {
		t.Errorf("LEGATO_REPO = %q", got)
	}
	if got := read("out"); got != opt.OutDir {
		t.Errorf("LEGATO_HOOK_OUT = %q, want %q", got, opt.OutDir)
	}
	info, err := os.Stat(opt.OutDir)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("out folder: %v, %v", info, err)
	}
}

func TestAHookThatFailsGivesItsExitCode(t *testing.T) {
	t.Parallel()
	res, err := Run(context.Background(), "exit 3", runOptions(t))
	if err != nil || res.ExitCode != 3 || res.TimedOut {
		t.Fatalf("Run = %+v, %v", res, err)
	}
}

func TestAHookPastItsTimeIsKilledWithEverythingItStarted(t *testing.T) {
	t.Parallel()
	opt := runOptions(t)
	opt.Timeout = 300 * time.Millisecond
	marker := filepath.Join(t.TempDir(), "child-lived")
	start := time.Now()
	res, err := Run(context.Background(), `(sleep 2; touch `+marker+`) & sleep 100`, opt)
	if err != nil || !res.TimedOut {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("Run took %s", took)
	}
	time.Sleep(2500 * time.Millisecond)
	if _, err := os.Stat(marker); err == nil {
		t.Error("the hook's background child outlived it")
	}
}

func TestAHookThatLeavesAChildRunningStillEnds(t *testing.T) {
	t.Parallel()
	start := time.Now()
	res, err := Run(context.Background(), `sleep 100 & echo started`, runOptions(t))
	if err != nil || res.ExitCode != 0 || res.TimedOut {
		t.Fatalf("Run = %+v, %v", res, err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("Run took %s", took)
	}
}

func TestTheHooksOutputGoesToItsLogOnly(t *testing.T) {
	t.Parallel()
	opt := runOptions(t)
	if _, err := Run(context.Background(), `echo SECRET-123; echo oops >&2; echo FILE-CONTENT > "$LEGATO_HOOK_OUT/.env"`, opt); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(opt.LogPath)
	if err != nil {
		t.Fatal(err)
	}
	log := string(data)
	if !strings.Contains(log, "SECRET-123") || !strings.Contains(log, "oops") {
		t.Errorf("log = %q", log)
	}
	if strings.Contains(log, "FILE-CONTENT") {
		t.Errorf("the log holds what the hook wrote to a file: %q", log)
	}
	info, err := os.Stat(opt.LogPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("log: %v, %v", info, err)
	}
}

func TestALongLogKeepsItsStartAndEnd(t *testing.T) {
	t.Parallel()
	opt := runOptions(t)
	if _, err := Run(context.Background(), `echo FIRST; head -c 3000000 /dev/zero | tr '\0' x; echo; echo LAST`, opt); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(opt.LogPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) > MaxLog+200 {
		t.Errorf("log is %d bytes", len(data))
	}
	log := string(data)
	if !strings.HasPrefix(log, "FIRST") || !strings.Contains(log, "LAST") || !strings.Contains(log, "cut") {
		t.Errorf("log starts %q, ends %q", log[:20], log[len(log)-40:])
	}
}

func TestARunAgainStartsFromAnEmptyOutFolder(t *testing.T) {
	t.Parallel()
	opt := runOptions(t)
	if _, err := Run(context.Background(), `echo old > "$LEGATO_HOOK_OUT/stale"`, opt); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(context.Background(), `ls -A > "$LEGATO_HOOK_OUT/listed"`, opt); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(opt.OutDir, "listed"))
	if strings.Contains(string(data), "stale") {
		t.Errorf("the out folder kept the last run's files: %q", data)
	}
}

func mustEval(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
