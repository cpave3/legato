package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/engram"
	"github.com/cpave3/legato/internal/engine/store"
)

// spawnUnwindFixture spawns a Chimera agent as an engram, with learning and
// tmux options: every part of a spawn that a later failure must take back.
type spawnUnwindFixture struct {
	db   *store.Store
	tmux *mockTmux
	cli  *fakeEngramCLI
	svc  AgentService
}

func newSpawnUnwindFixture(t *testing.T) *spawnUnwindFixture {
	t.Helper()
	t.Setenv("LEGATO_HOME", t.TempDir())
	ctx := context.Background()
	db := newServiceTestStore(t)
	createTask(t, db, "task-1")
	if err := db.SetCodeContext(ctx, "task-1", &store.CodeContext{Repo: "git@github.com:Acme/Widget.git"}); err != nil {
		t.Fatal(err)
	}
	mt := newMockTmux()
	svc := NewAgentService(db, mt, t.TempDir(), AgentServiceOptions{
		Adapter:                &fakeAdapter{name: "chimera"},
		LearningPromptProvider: NewLearningService(db, nil),
		LearningPromptMaxItems: 10, LearningPromptMaxBytes: 2048,
		BinaryPath: "/opt/legato",
	})
	cli := &fakeEngramCLI{where: testWhere, ids: []engram.Identity{{Name: "mneme"}}, boot: engram.BootResult{Packet: "# mneme\n"}}
	engrams, _ := bootService(cli)
	svc.(interface{ SetEngrams(AgentEngrams) }).SetEngrams(engrams)
	return &spawnUnwindFixture{db: db, tmux: mt, cli: cli, svc: svc}
}

func (f *spawnUnwindFixture) spawn(opt AgentSpawnOptions) error {
	opt.Engram = "mneme"
	return f.svc.SpawnAgent(context.Background(), "task-1", 80, 24, opt)
}

// failWrite makes the store refuse one write from now on.
func (f *spawnUnwindFixture) failWrite(t *testing.T, write string) {
	t.Helper()
	if _, err := f.db.DB().Exec(fmt.Sprintf(`CREATE TRIGGER refuse_write BEFORE %s BEGIN SELECT RAISE(ABORT, 'disk is full'); END`, write)); err != nil {
		t.Fatal(err)
	}
}

// secrets are the Chimera launch secrets left on disk.
func (f *spawnUnwindFixture) secrets(t *testing.T) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(os.Getenv("LEGATO_HOME"), "agents", "*", "chimera-launch-*", "server-secret"))
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

// assertNothingLeft checks that the failed spawn left nothing running.
func (f *spawnUnwindFixture) assertNothingLeft(t *testing.T) {
	t.Helper()
	if f.tmux.sessionAlive("legato-task-1") {
		t.Error("the tmux session is still alive")
	}
	if session, err := f.db.GetAgentSessionByTaskID(context.Background(), "task-1"); err == nil && session.Status == "running" {
		t.Errorf("the agent session is still %s", session.Status)
	}
	var statuses []string
	if err := f.db.DB().Select(&statuses, `SELECT status FROM executions WHERE status = 'running'`); err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 0 {
		t.Errorf("%d executions are still running", len(statuses))
	}
	if secrets := f.secrets(t); len(secrets) != 0 {
		t.Errorf("launch secrets left on disk: %v", secrets)
	}
	if len(f.cli.ended) == 0 {
		t.Error("the engram session it booted was not ended")
	}
}

func TestASpawnThatCannotRecordItselfLeavesNothingRunning(t *testing.T) {
	for _, tc := range []struct {
		name, write, want string
		opt               AgentSpawnOptions
	}{
		{"the execution", "INSERT ON executions", "creating execution", AgentSpawnOptions{}},
		{"that the checkout is read-only", "UPDATE OF read_only ON executions", "marking the execution read-only", AgentSpawnOptions{ReadOnlyCheckout: true}},
		{"the engram", "UPDATE OF engram ON executions", "recording the engram", AgentSpawnOptions{}},
		{"the engram's store", "UPDATE OF engram_home ON executions", "recording the engram's store", AgentSpawnOptions{EngramHome: "/srv/engram"}},
		{"the agent session", "INSERT ON agent_sessions", "recording agent session", AgentSpawnOptions{}},
		{"the launch secret", "INSERT ON chimera_launch_secrets", "recording Chimera launch authentication", AgentSpawnOptions{}},
		{"the execution's session", "UPDATE OF agent_session_id ON executions", "linking execution to agent session", AgentSpawnOptions{}},
		{"the learning manifest's session", "UPDATE OF agent_session_id ON learning_prompt_manifests", "binding learning prompt manifest", AgentSpawnOptions{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSpawnUnwindFixture(t)
			f.failWrite(t, tc.write)
			err := f.spawn(tc.opt)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "disk is full") {
				t.Fatalf("spawn error = %v, want %q and its cause", err, tc.want)
			}
			f.assertNothingLeft(t)
		})
	}
}

func TestASpawnThatTmuxRefusesLeavesNothingRunning(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		refuse     func(*mockTmux)
	}{
		{"the session", "spawning tmux session", func(m *mockTmux) { m.spawnErr = errors.New("no server") }},
		{"a status option", "setting tmux status option", func(m *mockTmux) { m.setOptionErr = errors.New("no server") }},
		{"the launch", "launching the agent", func(m *mockTmux) { m.runInPaneErr = errors.New("no server") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSpawnUnwindFixture(t)
			tc.refuse(f.tmux)
			err := f.spawn(AgentSpawnOptions{})
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "no server") {
				t.Fatalf("spawn error = %v, want %q and its cause", err, tc.want)
			}
			f.assertNothingLeft(t)
		})
	}
}

func TestATmuxOptionThatCannotBeSetStopsTheSpawn(t *testing.T) {
	db := newServiceTestStore(t)
	createTask(t, db, "task-1")
	mt := newMockTmux()
	mt.setOptionErr = errors.New("no server")
	svc := NewAgentService(db, mt, t.TempDir(), AgentServiceOptions{TmuxOptions: map[string]string{"mouse": "on"}})
	err := svc.SpawnAgent(context.Background(), "task-1", 0, 0)
	if err == nil || !strings.Contains(err.Error(), "setting tmux option mouse") {
		t.Fatalf("spawn error = %v", err)
	}
	if mt.sessionAlive("legato-task-1") {
		t.Fatal("the tmux session is still alive")
	}
}

// The launch secret is the agent's own for as long as it runs.
func TestASpawnThatSucceedsKeepsItsLaunchSecretAndItsEngram(t *testing.T) {
	f := newSpawnUnwindFixture(t)
	if err := f.spawn(AgentSpawnOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(f.secrets(t)) != 1 || len(f.cli.ended) != 0 || !f.tmux.sessionAlive("legato-task-1") {
		t.Fatalf("secrets %v, engram sessions ended %d, alive %v", f.secrets(t), len(f.cli.ended), f.tmux.sessionAlive("legato-task-1"))
	}
}

// A task whose agent failed to start can be started again.
func TestATaskWhoseSpawnFailedCanBeSpawnedAgain(t *testing.T) {
	f := newSpawnUnwindFixture(t)
	f.tmux.runInPaneErr = errors.New("no server")
	if err := f.spawn(AgentSpawnOptions{}); err == nil {
		t.Fatal("the spawn succeeded")
	}
	f.tmux.runInPaneErr = nil
	if err := f.spawn(AgentSpawnOptions{}); err != nil {
		t.Fatal(err)
	}
}

func TestAWorkersScopeIsCheckedAgainstItsActiveSiblings(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "shared.go"), []byte("package a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	spawn := func(t *testing.T, strict bool) (AgentService, *mockTmux, error) {
		svc, db, mt := newTestAgentService(t)
		createTask(t, db, "parent")
		createTask(t, db, "st-new")
		if err := db.CreateSubtask(context.Background(), store.Subtask{ID: "st-old", ParentTaskID: "parent", Title: "older", Role: "worker", Status: "in_progress", ScopeGlobs: `["*.go"]`}); err != nil {
			t.Fatal(err)
		}
		err := svc.SpawnAgent(context.Background(), "st-new", 0, 0, AgentSpawnOptions{
			Role: "worker", ParentTaskID: "parent", SubtaskID: "st-new", Scope: []string{"shared.go"}, StrictScope: strict, WorkingDir: dir})
		return svc, mt, err
	}
	t.Run("strictly, it is refused", func(t *testing.T) {
		_, mt, err := spawn(t, true)
		if err == nil || !strings.Contains(err.Error(), "scope conflict with active sibling sub-task st-old") {
			t.Fatalf("spawn error = %v", err)
		}
		if mt.sessionAlive("legato-st-new") {
			t.Fatal("the worker started")
		}
	})
	t.Run("otherwise, it starts and the overlap is reported", func(t *testing.T) {
		svc, _, err := spawn(t, false)
		if err != nil {
			t.Fatal(err)
		}
		conflicts := svc.(interface{ LastSpawnConflicts() []AgentSpawnConflict }).LastSpawnConflicts()
		if len(conflicts) != 1 || conflicts[0].SiblingSubtaskID != "st-old" {
			t.Fatalf("conflicts = %+v", conflicts)
		}
	})
}
