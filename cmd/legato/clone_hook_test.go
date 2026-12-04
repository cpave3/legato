package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// hookedClone is a configuration whose acme/widget clones run hook, and a
// live clone of it for task1. It returns the clone's ID and folder.
func hookedClone(t *testing.T, hook string) (int64, string) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "legato.db")
	storetest.CopyTo(t, dbPath)
	raw := "db: {path: " + dbPath + "}\ndata_dir: " + t.TempDir() + "\n"
	if hook != "" {
		raw += "agents:\n  clone_hooks:\n    - repo: acme/widget\n      run: '" + hook + "'\n"
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LEGATO_CONFIG", path)
	for _, name := range []string{"LEGATO_TASK_ID", "LEGATO_EXECUTION_ID", "LEGATO_BROKER_SOCKET", "LEGATO_BROKER_TOKEN", "LEGATO_SANDBOXED"} {
		t.Setenv(name, "")
	}
	clone := setupClone(t, "")
	if err := os.WriteFile(filepath.Join(clone, ".gitignore"), []byte(".env\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	db, err := store.New(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	id, err := db.CreateJobClone(context.Background(), store.JobClone{ExecutionID: "ex-2", TaskID: "task1", Repo: "acme/widget", Path: clone, CreatedAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	return id, clone
}

func TestTheOperatorRunsACloneHookAgainAndReadsItsOutput(t *testing.T) {
	id, clone := hookedClone(t, `echo SECRET-123; echo V=2 > "$LEGATO_HOOK_OUT/.env"`)

	out, code := runCLICaptured(t, "clone", "hook", "--task", "task1")
	if code != exitOK || !strings.Contains(out, "acme/widget") || !strings.Contains(out, ".env") || strings.Contains(out, "SECRET-123") {
		t.Fatalf("clone hook: %d\n%s", code, out)
	}
	if data, err := os.ReadFile(filepath.Join(clone, ".env")); err != nil || string(data) != "V=2\n" {
		t.Errorf(".env = %q, %v", data, err)
	}

	out, code = runCLICaptured(t, "clone", "hook", "--clone", fmt.Sprint(id), "--show")
	if code != exitOK || !strings.Contains(out, "ok") || strings.Contains(out, "SECRET-123") {
		t.Errorf("--show: %d\n%s", code, out)
	}
	out, code = runCLICaptured(t, "clone", "hook", "--clone", fmt.Sprint(id), "--log")
	if code != exitOK || !strings.Contains(out, "SECRET-123") {
		t.Errorf("--log: %d\n%s", code, out)
	}
}

func TestACloneHookIsNeverRunFromAnAgentSession(t *testing.T) {
	hookedClone(t, `true`)
	t.Setenv("LEGATO_SANDBOXED", "1")
	t.Setenv("LEGATO_BROKER_SOCKET", "/nonexistent")
	t.Setenv("LEGATO_BROKER_TOKEN", "lgb_x")
	out, code := runCLICaptured(t, "clone", "hook", "--task", "task1", "--json")
	if code == exitOK || !strings.Contains(out, "operator") {
		t.Errorf("in a session: %d\n%s", code, out)
	}
}

func TestACloneWithNoHookSaysSo(t *testing.T) {
	id, _ := hookedClone(t, "")
	out, code := runCLICaptured(t, "clone", "hook", "--clone", fmt.Sprint(id), "--json")
	if code == exitOK || !strings.Contains(out, "clone_hooks") {
		t.Errorf("no hook: %d\n%s", code, out)
	}
}

