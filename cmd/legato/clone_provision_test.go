package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

const operatorSecret = "hunter2-the-secret"

// provisionedHost is a host whose configuration turns provisioning of
// acme/widget on (or not), serving the broker to task1's session ex-2, which
// works in a clone of it. It returns the clone's folder.
func provisionedHost(t *testing.T, mode string) (clone, socket, token string) {
	t.Helper()
	db, dbPath, _, _ := brokerFixture(t)
	primary := t.TempDir()
	for name, content := range map[string]string{
		".yggdrasil.toml": "[provision]\ncopy = [\".env.local\"]\n[hooks]\npost_create = [\"echo $YG_EVENT $YG_AGENT_OWNED $LEGATO_CLONE $YG_PRIMARY $YG_WORKTREE > ran.txt\"]\n",
		".env.local":      operatorSecret,
	} {
		if err := os.WriteFile(filepath.Join(primary, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	raw := "db: {path: " + dbPath + "}\nrepositories:\n  - {name: Widget, repo: acme/widget, primary_dir: " + primary + "}\n"
	if mode != "" {
		raw += "agents:\n  provision:\n    - {repo: acme/widget, mode: " + mode + "}\n"
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LEGATO_CONFIG", path)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}

	clone = setupClone(t, "")
	if err := os.WriteFile(filepath.Join(clone, ".gitignore"), []byte(".env.local\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := db.CreateJobClone(ctx, store.JobClone{ExecutionID: "ex-2", TaskID: "task1", Repo: "acme/widget", Path: clone, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateExecution(ctx, store.Execution{ID: "ex-2", Kind: store.ExecutionInteractive, Status: store.ExecutionRunning, TaskID: "task1", ExecutionTaskID: "task1",
		WorkingDir: clone, StartedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	token = "lgb_clone"
	if err := db.SetExecutionBrokerToken(ctx, "ex-2", service.HashBrokerToken(token)); err != nil {
		t.Fatal(err)
	}
	host := startBrokerHost(ctx, db, shortDir(t), brokerHostOptions{Deps: hostBrokerDeps(cfg, db, nil, nil, nil, nil, nil, nil, nil)})
	t.Cleanup(host.Stop)
	return clone, host.SocketPath(), token
}

func captureCommand(t *testing.T, args ...string) (code int, out string) {
	t.Helper()
	out = captureStdout(t, func() int { code = runCLI(args); return 0 })
	return code, out
}

func TestAnAgentProvisionsItsOwnCloneAndRunsItsCommands(t *testing.T) {
	clone, socket, token := provisionedHost(t, "on")
	t.Setenv("LEGATO_BROKER_SOCKET", socket)
	t.Setenv("LEGATO_BROKER_TOKEN", token)
	t.Setenv("LEGATO_SANDBOXED", "1")

	code, out := captureCommand(t, "clone", "provision")

	if code != exitOK || !strings.Contains(out, "copied: .env.local") || strings.Contains(out, operatorSecret) {
		t.Fatalf("exit %d: %s", code, out)
	}
	if data, err := os.ReadFile(filepath.Join(clone, ".env.local")); err != nil || string(data) != operatorSecret {
		t.Errorf("not copied: %v", err)
	}
	ran, err := os.ReadFile(filepath.Join(clone, "ran.txt"))
	if err != nil || !strings.HasPrefix(string(ran), "post_create 1 1 /") || !strings.HasSuffix(strings.TrimSpace(string(ran)), clone) {
		t.Errorf("ran %q (%v)", ran, err)
	}
	if status, _ := os.ReadFile(filepath.Join(clone, ".git", "legato-setup.status")); string(status) != "0\n" {
		t.Errorf("status %q", status)
	}
	// Only ever its own.
	for _, args := range [][]string{{"--clone", "1"}, {"--task", "task1"}} {
		if code, _ := captureCommand(t, append([]string{"clone", "provision"}, args...)...); code != exitForbidden {
			t.Errorf("%v in a session: exit %d", args, code)
		}
	}
	if forwardable([]string{"clone", "provision", "--clone", "1"}) {
		t.Error("a sandboxed agent can have the host run clone provision whole")
	}
}

func TestJSONOnlyChangesHowCloneProvisionAnswers(t *testing.T) {
	for name, fails := range map[string]bool{"commands that succeed": false, "a command that fails": true} {
		t.Run(name, func(t *testing.T) {
			clone, socket, token := provisionedHost(t, "on")
			t.Setenv("LEGATO_BROKER_SOCKET", socket)
			t.Setenv("LEGATO_BROKER_TOKEN", token)
			if fails { // the clone's own setup wins
				if err := os.WriteFile(filepath.Join(clone, ".legato.toml"), []byte("[setup]\nrun = [\"echo chatter > ran.txt; echo chatter; exit 7\"]\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			code, out := captureCommand(t, "clone", "provision", "--json")

			if _, err := os.Stat(filepath.Join(clone, "ran.txt")); err != nil {
				t.Error("the commands did not run")
			}
			if failed := code != exitOK; failed != fails {
				t.Errorf("exit %d", code)
			}
			if fails {
				if strings.Contains(out, "chatter") {
					t.Errorf("stdout has the commands' output: %s", out)
				}
				return
			}
			var envelope struct {
				OK   bool                       `json:"ok"`
				Data service.CloneProvisionView `json:"data"`
			}
			if err := json.Unmarshal([]byte(out), &envelope); err != nil || !envelope.OK || envelope.Data.Commands != service.CloneCommandsOK {
				t.Errorf("stdout is not only the envelope (%v): %s", err, out)
			}
		})
	}
}

func TestAnAgentCannotTurnProvisioningOn(t *testing.T) {
	clone, socket, token := provisionedHost(t, "")
	t.Setenv("LEGATO_BROKER_SOCKET", socket)
	t.Setenv("LEGATO_BROKER_TOKEN", token)

	code, _ := captureCommand(t, "clone", "provision")

	if _, err := os.Lstat(filepath.Join(clone, ".env.local")); code != exitForbidden || err == nil {
		t.Errorf("exit %d, copied %v", code, err == nil)
	}
}

func TestTheOperatorProvisionsARunningTasksClone(t *testing.T) {
	clone, _, _ := provisionedHost(t, "on")
	t.Setenv("LEGATO_BROKER_SOCKET", "")
	t.Setenv("LEGATO_BROKER_TOKEN", "")
	t.Setenv("LEGATO_SANDBOXED", "")
	var told []string
	old := newCloneNotifier
	t.Cleanup(func() { newCloneNotifier = old })
	newCloneNotifier = func(*config.Config, *store.Store) func(context.Context, string, string) error {
		return func(_ context.Context, taskID, message string) error {
			told = append(told, taskID+" "+message)
			return nil
		}
	}

	code, out := captureCommand(t, "clone", "provision", "--task", "task1")

	if code != exitOK || !strings.Contains(out, "copied: .env.local") || !strings.Contains(out, "task1: told") || strings.Contains(out, operatorSecret) {
		t.Fatalf("exit %d: %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(clone, "ran.txt")); err == nil {
		t.Error("the clone's commands ran on the host")
	}
	if len(told) != 1 || !strings.HasPrefix(told[0], "task1 [legato clone setup] ") {
		t.Errorf("told %q", told)
	}
	for args, want := range map[string]int{"": exitUsage, "--clone 99": exitNotFound, "--task other": exitNotFound, "--clone x": exitUsage} {
		if code, _ := captureCommand(t, append([]string{"clone", "provision"}, strings.Fields(args)...)...); code != want {
			t.Errorf("%q: exit %d, want %d", args, code, want)
		}
	}
}
