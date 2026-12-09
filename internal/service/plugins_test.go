package service

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/plugins"
	"github.com/cpave3/legato/internal/engine/sandbox"
	"github.com/cpave3/legato/internal/engine/store"
)

const pluginManifest = `name: report
description: A report
adds:
  agent_button: {label: Report, page: index.html}
requires:
  paths: [{name: tool, path: TOOL}]
  commands: [sh]
actions:
  run:
    command: [./run.sh, --json]
    args: {from: {type: commit}}
  slow: {command: [./slow.sh], timeout: 1}
  loud: {command: [./loud.sh]}
`

type pluginFixture struct {
	svc             *PluginService
	db              *store.Store
	checkout, home  string
	plugins, secret string
}

// newPluginFixture has one plugin, report, and a running agent task1 in a
// checkout, with run.sh as the plugin's action.
func newPluginFixture(t *testing.T, backend sandbox.Backend, run string) pluginFixture {
	t.Helper()
	ctx := context.Background()
	// Not under /tmp, which the sandbox covers with its own.
	root, err := os.MkdirTemp("/var/tmp", "lgplugin")
	if os.IsNotExist(err) {
		// Minimal hosts may have no /var/tmp.
		if cwd, cwdErr := os.Getwd(); cwdErr == nil && !within(cwd, "/tmp") {
			root, err = os.MkdirTemp(cwd, ".lgplugin-")
		}
	}
	if err != nil {
		t.Skipf("no scratch directory outside /tmp: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	f := pluginFixture{db: newBriefingStore(t), home: filepath.Join(root, "home"), plugins: filepath.Join(root, "home", ".legato", "plugins")}
	tool := filepath.Join(root, "tool")
	f.secret = filepath.Join(f.home, ".ssh", "id")
	f.checkout = filepath.Join(root, "checkout")
	for name, text := range map[string]string{
		f.secret: "secret", tool: "the tool",
		filepath.Join(f.plugins, "report", "PLUGIN.yaml"): strings.Replace(pluginManifest, "TOOL", tool, 1),
		filepath.Join(f.plugins, "report", "index.html"):  "<h1>Report</h1>",
		filepath.Join(f.plugins, "report", "run.sh"):      "#!/bin/sh\n" + run,
		filepath.Join(f.plugins, "report", "slow.sh"):     "#!/bin/sh\nsleep 30",
		filepath.Join(f.plugins, "report", "loud.sh"):     "#!/bin/sh\nhead -c 5000000 /dev/zero | tr '\\0' x",
		filepath.Join(f.checkout, "README"):               "hello\n",
	} {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, f.checkout, "init", "-q", "-b", "main")
	gitIn(t, f.checkout, "add", ".")
	gitIn(t, f.checkout, "commit", "-q", "-m", "first")
	if err := f.db.CreateTask(ctx, store.Task{ID: "task1", Title: "Login", Status: "Doing"}); err != nil {
		t.Fatal(err)
	}
	runningAgentIn(t, f.db, "task1", f.checkout)
	f.svc = NewPluginService(f.plugins, f.db, PluginSandbox{Backend: backend, Base: SandboxPlanInput{
		Home: f.home, DataDir: filepath.Join(root, "data"), ScratchDir: filepath.Join(root, "scratch"), RuntimeDir: filepath.Join(root, "run", "legato"),
	}})
	return f
}

func withBwrap(t *testing.T) sandbox.Backend {
	t.Helper()
	if _, err := exec.LookPath("bwrap"); err != nil {
		t.Skip("bwrap not installed")
	}
	if out, err := exec.Command("bwrap", "--unshare-net", "--ro-bind", "/", "/", "true").CombinedOutput(); err != nil {
		t.Skipf("bwrap cannot run here: %v: %s", err, out)
	}
	return sandbox.Bwrap{}
}

func TestPluginsAreListedWithTheirStateAndOfferedWhenOn(t *testing.T) {
	t.Parallel()
	f := newPluginFixture(t, &fakeBackend{}, "true")
	ctx := context.Background()
	if err := os.MkdirAll(filepath.Join(f.plugins, "broken"), 0o755); err != nil {
		t.Fatal(err)
	}
	list, err := f.svc.List(ctx)
	if err != nil || len(list) != 2 || list[0].Err == "" || !list[1].Enabled || list[1].Label != "Report" || len(list[1].Actions) != 3 {
		t.Fatalf("%+v, %v", list, err)
	}
	offered, err := f.svc.ForAgents(ctx, "task1")
	if err != nil || len(offered) != 1 || offered[0].Name != "report" || len(offered[0].Missing) != 0 {
		t.Errorf("%+v, %v", offered, err)
	}
	if err := f.svc.SetEnabled(ctx, "broken", true); !errors.Is(err, ErrPluginNotFound) {
		t.Errorf("turning on a broken one: %v", err)
	}
	if err := f.svc.SetEnabled(ctx, "report", false); err != nil {
		t.Fatal(err)
	}
	if offered, _ := f.svc.ForAgents(ctx, "task1"); len(offered) != 0 {
		t.Errorf("offered while off: %+v", offered)
	}
	for what, err := range map[string]error{
		"page": second(f.svc.Page(ctx, "report", "")), "context": second(f.svc.Context(ctx, "report", "task1", "")),
		"run":   second(f.svc.Run(ctx, "report", "task1", "run", nil)),
		"value": second(f.svc.PutValue(ctx, "report", "task1", "k", json.RawMessage("1"))),
	} {
		if !errors.Is(err, ErrPluginNotFound) {
			t.Errorf("%s while off: %v", what, err)
		}
	}
}

func second[T any](_ T, err error) error { return err }

func TestAPluginsPageIsToldOfTheAgent(t *testing.T) {
	t.Parallel()
	f := newPluginFixture(t, &fakeBackend{}, "true")
	got, err := f.svc.Context(context.Background(), "report", "task1", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Task != (PluginTask{ID: "task1", Title: "Login"}) || got.Agent.Tool != "claude-code" || got.WorkTree != f.checkout || got.Branch != "main" || got.Changes.BaseRef != "main" || got.Head == "" {
		t.Errorf("%+v", got)
	}
}

func TestAPluginKeepsValuesForTheTask(t *testing.T) {
	t.Parallel()
	f := newPluginFixture(t, &fakeBackend{}, "true")
	ctx := context.Background()
	if _, err := f.svc.PutValue(ctx, "report", "task1", "last", json.RawMessage(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	if got, err := f.svc.Value(ctx, "report", "task1", "last"); err != nil || got.Value != `{"a":1}` {
		t.Errorf("%+v, %v", got, err)
	}
	for key, value := range map[string]string{"../x": "1", "": "1", "bad": "{", "big": `"` + strings.Repeat("x", PluginMaxValueBytes) + `"`} {
		if _, err := f.svc.PutValue(ctx, "report", "task1", key, json.RawMessage(value)); !errors.Is(err, ErrPluginValue) {
			t.Errorf("%q: %v", key, err)
		}
	}
	if err := f.svc.DeleteValue(ctx, "report", "task1", "last"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Value(ctx, "report", "task1", "last"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("after deleting: %v", err)
	}
}

func TestAnActionIsRefusedRatherThanRunOutsideTheSandbox(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, backend := range map[string]sandbox.Backend{"none": nil, "missing": &fakeBackend{missing: true}} {
		f := newPluginFixture(t, backend, "true")
		if _, err := f.svc.Run(ctx, "report", "task1", "run", nil); !errors.Is(err, ErrPluginSandbox) {
			t.Errorf("%s: %v", name, err)
		}
	}
	f := newPluginFixture(t, &fakeBackend{}, "true")
	if _, err := f.svc.Run(ctx, "report", "task1", "other", nil); !errors.Is(err, ErrPluginAction) {
		t.Errorf("an action it has not: %v", err)
	}
	if _, err := f.svc.Run(ctx, "report", "task1", "run", map[string]json.RawMessage{"from": json.RawMessage(`"HEAD"`)}); !errors.Is(err, ErrPluginArgs) {
		t.Errorf("bad arguments: %v", err)
	}
	if err := os.Remove(filepath.Join(filepath.Dir(f.checkout), "tool")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Run(ctx, "report", "task1", "run", nil); !errors.Is(err, ErrPluginRequires) {
		t.Errorf("a required path missing: %v", err)
	}
}

func TestAnActionsSandboxHasNoWorkTreeThatHoldsTheHome(t *testing.T) {
	t.Parallel()
	f := newPluginFixture(t, &fakeBackend{}, "true")
	gitIn(t, f.home, "init", "-q", "-b", "main")
	gitIn(t, f.home, "commit", "-q", "--allow-empty", "-m", "first")
	runningAgentIn(t, f.db, "atHome", f.home)
	if _, err := f.svc.Run(context.Background(), "report", "atHome", "run", nil); !errors.Is(err, ErrPluginPaths) {
		t.Errorf("a work tree that is the home: %v", err)
	}
}

func TestAnActionsSandboxHasNoGitFolderThatHoldsTheHome(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	in := SandboxPlanInput{Home: home, WorkDir: filepath.Join(home, "work"), GitCommonDir: filepath.Dir(home)}
	if _, err := actionPlan(in, plugins.Plugin{Path: filepath.Join(home, "plugin")}); err == nil {
		t.Error("a git folder that holds the home was shown")
	}
}

// What an action can and cannot do, in the real sandbox.
func TestAnActionRunsInASandboxOfItsOwn(t *testing.T) {
	t.Parallel()
	backend := withBwrap(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	f := newPluginFixture(t, backend, `
cat > /tmp/in
echo "args $*"
echo "stdin $(cat /tmp/in)"
echo "cwd $(pwd)"
echo "head $(git log --format=%s -1)"
echo "tool $(cat "$LEGATO_PLUGIN_PATH_TOOL")"
echo "env $(env | cut -d= -f1 | sort | tr '\n' ' ')"
touch written 2>/dev/null && echo WROTE-TREE
touch .git/written 2>/dev/null && echo WROTE-GIT
touch "$LEGATO_PLUGIN_DIR/written" 2>/dev/null && echo WROTE-PLUGIN
touch "$HOME/ok" /tmp/ok && echo wrote-scratch
ls -A "$HOME" | tr '\n' ' '
cat SECRET 2>/dev/null && echo READ-SECRET
(exec 3<>/dev/tcp/127.0.0.1/PORT) 2>/dev/null && echo REACHED-HOST
echo "interfaces $(ls /sys/class/net 2>/dev/null | tr '\n' ' ') $(tail -n +3 /proc/net/dev | cut -d: -f1 | tr -d ' ' | tr '\n' ' ')"
`)
	script := filepath.Join(f.plugins, "report", "run.sh")
	text, _ := os.ReadFile(script)
	fixed := strings.NewReplacer("SECRET 2>", f.secret+" 2>", "PORT", port, "#!/bin/sh", "#!/bin/bash").Replace(string(text))
	if err := os.WriteFile(script, []byte(fixed), 0o755); err != nil {
		t.Fatal(err)
	}
	commit := gitIn(t, f.checkout, "rev-parse", "HEAD")
	got, err := f.svc.Run(context.Background(), "report", "task1", "run", map[string]json.RawMessage{"from": json.RawMessage(`"` + commit + `"`)})
	if err != nil {
		t.Fatal(err)
	}
	if got.ExitCode != 0 {
		t.Fatalf("%+v", got)
	}
	for _, want := range []string{"args --json", `"args":{"from":"` + commit + `"}`, `"work_tree":"` + f.checkout + `"`, "cwd " + f.checkout, "head first", "tool the tool", "wrote-scratch"} {
		if !strings.Contains(got.Stdout, want) {
			t.Errorf("no %q in %s", want, got.Stdout)
		}
	}
	for _, never := range []string{"WROTE-TREE", "WROTE-GIT", "WROTE-PLUGIN", "READ-SECRET", "REACHED-HOST", "LEGATO_BROKER", "SSH_AUTH_SOCK", ".ssh"} {
		if strings.Contains(got.Stdout, never) {
			t.Errorf("%s in %s", never, got.Stdout)
		}
	}
	if entries, err := os.ReadDir(filepath.Join(filepath.Dir(f.checkout), "scratch")); err != nil || len(entries) != 0 {
		t.Errorf("scratch left: %v, %v", entries, err)
	}
}

func TestAnActionIsStoppedAtItsTimeLimitAndItsOutputCut(t *testing.T) {
	t.Parallel()
	f := newPluginFixture(t, withBwrap(t), "true")
	ctx := context.Background()
	start := time.Now()
	got, err := f.svc.Run(ctx, "report", "task1", "slow", nil)
	if err != nil || !got.TimedOut || time.Since(start) > 15*time.Second {
		t.Errorf("%+v, %v after %s", got, err, time.Since(start))
	}
	loud, err := f.svc.Run(ctx, "report", "task1", "loud", nil)
	if err != nil || !loud.Truncated || len(loud.Stdout) != PluginMaxStdout {
		t.Errorf("%d bytes, truncated %v, %v", len(loud.Stdout), loud.Truncated, err)
	}
	// The page that asked goes away: its action goes too.
	gone, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	if _, err := f.svc.Run(gone, "report", "task1", "slow", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("the request ended: %v", err)
	}
}

func TestAPluginRunsOneActionAtATimeForATask(t *testing.T) {
	t.Parallel()
	var runs pluginRuns
	done, ok := runs.start("a")
	if !ok {
		t.Fatal("the first did not start")
	}
	if _, ok := runs.start("a"); ok {
		t.Error("a second of the same started")
	}
	if _, ok := runs.start("b"); !ok {
		t.Error("another did not start")
	}
	if _, ok := runs.start("c"); ok {
		t.Error("more than the limit started")
	}
	done()
	if _, ok := runs.start("a"); !ok {
		t.Error("it did not start once the first was done")
	}
}

// A named slot's agent has the plugin's context and values of its card, and
// its own work tree.
func TestAPluginOfANamedSlotsAgent(t *testing.T) {
	t.Parallel()
	f := newPluginFixture(t, withBwrap(t), "git log --format=%s -1")
	ctx := context.Background()
	if err := f.db.CreateTask(ctx, store.Task{ID: "task2", Title: "Review", Status: "Doing"}); err != nil {
		t.Fatal(err)
	}
	id, err := f.db.InsertAgentSessionReturningID(ctx, store.AgentSession{TaskID: "task2", Slot: SlotReviewer, AgentKind: "codex", TmuxSession: AgentTmuxSession("task2", SlotReviewer), Status: "running"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.CreateExecution(ctx, store.Execution{ID: "ex-r", Kind: store.ExecutionInteractive, Status: store.ExecutionRunning, TaskID: "task2", ExecutionTaskID: "task2", AgentKind: "codex", AgentSessionID: &id, WorkingDir: f.checkout, StartedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	agent := AgentSlotKey("task2", SlotReviewer)
	if got, err := f.svc.Context(ctx, "report", agent, ""); err != nil || got.Task != (PluginTask{ID: "task2", Title: "Review"}) || got.WorkTree != f.checkout || got.Agent.ID != agent {
		t.Errorf("%+v, %v", got, err)
	}
	if got, err := f.svc.Run(ctx, "report", agent, "run", nil); err != nil || strings.TrimSpace(got.Stdout) != "first" {
		t.Errorf("%+v, %v", got, err)
	}
	if _, err := f.svc.PutValue(ctx, "report", agent, "k", json.RawMessage("1")); err != nil {
		t.Fatal(err)
	}
	if got, err := f.db.PluginValue(ctx, "report", "task2", "k"); err != nil || got.Value != "1" {
		t.Errorf("%+v, %v", got, err)
	}
}

// What a plugin requires can never be, hold or lead to an agent tool's state
// or the home folder.
func TestAnActionNeverSeesAgentState(t *testing.T) {
	t.Parallel()
	backend := withBwrap(t)
	for _, tc := range []struct {
		name, required string
		// secret is where the credential is, in the home folder.
		secret string
		setup  func(t *testing.T, f pluginFixture)
		// refused: the run is, else the secret is covered.
		refused bool
	}{
		{"Claude's folder", ".claude", ".claude/.credentials.json", nil, true},
		{"a file in it", ".claude/.credentials.json", ".claude/.credentials.json", nil, true},
		{"Codex's folder", ".codex", ".codex/auth.json", nil, true},
		{"Chimera's configuration", ".config/chimera", ".config/chimera/auth.json", nil, true},
		{"a folder above one", ".config", ".config/chimera/auth.json", nil, false},
		{"the home folder", "", ".claude/.credentials.json", nil, true},
		{"a configured account", "accounts/work", "accounts/work/.credentials.json", func(_ *testing.T, f pluginFixture) {
			f.svc.sandbox.AgentState = []string{filepath.Join(f.home, "accounts", "work")}
		}, true},
		{"what a link of the state leads to", "dotfiles/claude", "dotfiles/claude/.credentials.json", func(t *testing.T, f pluginFixture) {
			if err := os.Symlink(filepath.Join(f.home, "dotfiles", "claude"), filepath.Join(f.home, ".claude")); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"a folder above what a link leads to", "dotfiles", "dotfiles/claude/.credentials.json", func(t *testing.T, f pluginFixture) {
			if err := os.Symlink(filepath.Join(f.home, "dotfiles", "claude"), filepath.Join(f.home, ".claude")); err != nil {
				t.Fatal(err)
			}
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newPluginFixture(t, backend, `find "$LEGATO_PLUGIN_PATH_TOOL" -type f -exec cat {} + 2>/dev/null; echo ran`)
			secret := filepath.Join(f.home, tc.secret)
			if err := os.MkdirAll(filepath.Dir(secret), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(secret, []byte("TOKEN"), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.setup != nil {
				tc.setup(t, f)
			}
			manifest := strings.Replace(pluginManifest, "TOOL", filepath.Join(f.home, tc.required), 1)
			if err := os.WriteFile(filepath.Join(f.plugins, "report", "PLUGIN.yaml"), []byte(manifest), 0o644); err != nil {
				t.Fatal(err)
			}
			got, err := f.svc.Run(context.Background(), "report", "task1", "run", nil)
			if tc.refused {
				if !errors.Is(err, ErrPluginPaths) {
					t.Fatalf("it ran: %+v, %v", got, err)
				}
				return
			}
			if err != nil || !strings.Contains(got.Stdout, "ran") || strings.Contains(got.Stdout, "TOKEN") {
				t.Errorf("%+v, %v", got, err)
			}
		})
	}
}

// An action's sandbox forbids what an agent's does under $XDG_CONFIG_HOME:
// Obsidian Headless's login (LEG-834).
func TestAnActionNeverSeesObsidianHeadlesssFolderUnderXDGConfigHome(t *testing.T) {
	t.Parallel()
	f := newPluginFixture(t, &fakeBackend{}, "true")
	xdg := filepath.Join(filepath.Dir(f.home), "xdg")
	folder := filepath.Join(xdg, "obsidian-headless")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	f.svc.sandbox.Base.XDGConfigHome = xdg
	manifest := strings.Replace(pluginManifest, "TOOL", folder, 1)
	if err := os.WriteFile(filepath.Join(f.plugins, "report", "PLUGIN.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := f.svc.Run(context.Background(), "report", "task1", "run", nil); !errors.Is(err, ErrPluginPaths) {
		t.Errorf("it ran with $XDG_CONFIG_HOME/obsidian-headless: %+v, %v", got, err)
	}
}
