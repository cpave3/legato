package service

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// shellFixture is a task with a running agent working in a folder of its
// own, and the shells of the same store and tmux.
type shellFixture struct {
	db     *store.Store
	tmux   *mockTmux
	agents AgentService
	shells *OperatorShells
	dir    string
}

func newShellFixture(t *testing.T, environ ...string) shellFixture {
	t.Helper()
	db := storetest.New(t)
	mt := newMockTmux()
	agents := NewAgentService(db, mt, t.TempDir())
	createTask(t, db, "T1")
	dir := t.TempDir()
	if err := agents.SpawnAgent(context.Background(), "T1", 80, 24, AgentSpawnOptions{WorkingDir: dir}); err != nil {
		t.Fatal(err)
	}
	if environ == nil {
		environ = []string{"SHELL=/bin/zsh", "HOME=/home/op", "PATH=/home/op/.local/share/mise/shims:/usr/bin", "XDG_CONFIG_HOME=/home/op/.config"}
	}
	shells := NewOperatorShells(db, mt)
	shells.environ = func() []string { return environ }
	return shellFixture{db: db, tmux: mt, agents: agents, shells: shells, dir: dir}
}

func TestOpenShellStartsTheOperatorsLoginShellInTheAgentsFolder(t *testing.T) {
	t.Parallel()
	f := newShellFixture(t, "SHELL=/bin/zsh", "HOME=/home/op", "PATH=/home/op/bin:/usr/bin", "XDG_CONFIG_HOME=/home/op/.config",
		"LEGATO_HOME=/home/op/.legato", "LEGATO_EXECUTION_ID=ex-leak", "LEGATO_TASK_ID=leak", "TMUX=/tmp/tmux-1000/default,1,0", "TMUX_PANE=%3")
	shell, existing, err := f.shells.Open(context.Background(), "T1", 120, 40)
	if err != nil {
		t.Fatal(err)
	}
	if existing {
		t.Fatal("the first shell is new, not an open one")
	}
	want := OperatorShell{AgentID: "T1_shell", TaskID: "T1", TmuxSession: "legato-T1_shell", WorkingDir: f.dir}
	if shell.AgentID != want.AgentID || shell.TaskID != want.TaskID || shell.TmuxSession != want.TmuxSession || shell.WorkingDir != want.WorkingDir {
		t.Fatalf("shell = %+v, want %+v", shell, want)
	}
	if got := f.tmux.spawnDirs["legato-T1_shell"]; got != f.dir {
		t.Fatalf("shell started in %q, want the agent's folder %q", got, f.dir)
	}
	if got := f.tmux.spawnDims["legato-T1_shell"]; got != [2]int{120, 40} {
		t.Fatalf("shell size = %v", got)
	}
	// The login shell is the pane's own process: no sandbox wraps it.
	launches := f.tmux.paneLaunchesFor("legato-T1_shell")
	if len(launches) != 1 || !slices.Equal(launches[0], []string{"env", "SHELL=/bin/zsh", "/bin/zsh", "-l"}) {
		t.Fatalf("launches = %q, want the operator's login shell alone", launches)
	}
	env := f.tmux.envVars["legato-T1_shell"]
	for key, value := range map[string]string{"SHELL": "/bin/zsh", "HOME": "/home/op", "PATH": "/home/op/bin:/usr/bin", "XDG_CONFIG_HOME": "/home/op/.config", "LEGATO_HOME": "/home/op/.legato"} {
		if env[key] != value {
			t.Errorf("%s = %q, want Legato's own %q", key, env[key], value)
		}
	}
	// It is not an agent: nothing says it is one, and it is not inside
	// another tmux client.
	for _, key := range []string{"LEGATO_EXECUTION_ID", "LEGATO_TASK_ID", "LEGATO_SANDBOXED", "TMUX", "TMUX_PANE"} {
		if _, ok := env[key]; ok {
			t.Errorf("%s is set in the operator's shell", key)
		}
	}
}

func TestOpenShellWithoutSHELLFallsBackToSh(t *testing.T) {
	t.Parallel()
	f := newShellFixture(t, "HOME=/home/op")
	if _, _, err := f.shells.Open(context.Background(), "T1", 80, 24); err != nil {
		t.Fatal(err)
	}
	if launches := f.tmux.paneLaunchesFor("legato-T1_shell"); len(launches) != 1 || !slices.Equal(launches[0], []string{"env", "SHELL=/bin/sh", "/bin/sh", "-l"}) {
		t.Fatalf("launches = %q", launches)
	}
}

func TestOpenShellAgainGoesToTheOpenOne(t *testing.T) {
	t.Parallel()
	f := newShellFixture(t)
	ctx := context.Background()
	if _, _, err := f.shells.Open(ctx, "T1", 80, 24); err != nil {
		t.Fatal(err)
	}
	// From the agent, and from the shell itself.
	for _, id := range []string{"T1", "T1_shell"} {
		shell, existing, err := f.shells.Open(ctx, id, 80, 24)
		if err != nil {
			t.Fatal(err)
		}
		if !existing || shell.AgentID != "T1_shell" {
			t.Fatalf("Open(%s) = %+v, existing %v; want the open shell", id, shell, existing)
		}
	}
	if launches := f.tmux.paneLaunchesFor("legato-T1_shell"); len(launches) != 1 {
		t.Fatalf("shell launched %d times, want once", len(launches))
	}
}

func TestOpenShellOnANamedSlotsAgentIsTheCardsShellInThatAgentsFolder(t *testing.T) {
	t.Parallel()
	f := newShellFixture(t)
	ctx := context.Background()
	reviewDir := t.TempDir()
	if err := f.agents.SpawnAgent(ctx, "T1", 80, 24, AgentSpawnOptions{Slot: SlotReviewer, WorkingDir: reviewDir}); err != nil {
		t.Fatal(err)
	}
	shell, _, err := f.shells.Open(ctx, "T1_reviewer", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	if shell.AgentID != "T1_shell" || shell.WorkingDir != reviewDir {
		t.Fatalf("shell = %+v, want the card's shell in the reviewer's folder", shell)
	}
}

func TestOpenShellRefusesAnAgentWithNoWorkingFolder(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	mt := newMockTmux()
	createTask(t, db, "T2")
	// A session recorded before executions: no working folder.
	if err := db.InsertAgentSession(context.Background(), store.AgentSession{TaskID: "T2", TmuxSession: "legato-T2", Command: "shell", AgentKind: "shell", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	shells := NewOperatorShells(db, mt)
	_, _, err := shells.Open(context.Background(), "T2", 80, 24)
	if !errors.Is(err, ErrShellNoFolder) {
		t.Fatalf("err = %v, want ErrShellNoFolder", err)
	}
	if mt.sessionAlive("legato-T2_shell") {
		t.Fatal("a shell was started anyway")
	}
}

func TestOpenShellRefusesAFolderThatIsGone(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	mt := newMockTmux()
	agents := NewAgentService(db, mt, t.TempDir())
	createTask(t, db, "T3")
	gone := filepath.Join(t.TempDir(), "removed")
	if err := agents.SpawnAgent(context.Background(), "T3", 80, 24, AgentSpawnOptions{WorkingDir: gone}); err != nil {
		t.Fatal(err)
	}
	_, _, err := NewOperatorShells(db, mt).Open(context.Background(), "T3", 80, 24)
	if !errors.Is(err, ErrShellNoFolder) {
		t.Fatalf("err = %v, want ErrShellNoFolder", err)
	}
}

func TestOpenShellRefusesATaskWithNoAgent(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	createTask(t, db, "T4")
	_, _, err := NewOperatorShells(db, newMockTmux()).Open(context.Background(), "T4", 80, 24)
	if !errors.Is(err, ErrShellNoAgent) {
		t.Fatalf("err = %v, want ErrShellNoAgent", err)
	}
}

func TestShellOutlivesItsAgentAndEndsWithItsSession(t *testing.T) {
	t.Parallel()
	f := newShellFixture(t)
	ctx := context.Background()
	if _, _, err := f.shells.Open(ctx, "T1", 80, 24); err != nil {
		t.Fatal(err)
	}
	if err := f.agents.KillAgent(ctx, "T1"); err != nil {
		t.Fatal(err)
	}
	shells, err := f.shells.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(shells) != 1 || shells[0].AgentID != "T1_shell" || shells[0].WorkingDir != f.dir || shells[0].Title != "Test T1" {
		t.Fatalf("shells after the agent stopped = %+v, want the shell still open", shells)
	}
	// The operator types exit: its tmux session ends, and so does the slot.
	f.tmux.markSessionDead("legato-T1_shell")
	if shells, _ := f.shells.List(ctx); len(shells) != 0 {
		t.Fatalf("shells = %+v, want none once it exited", shells)
	}
}

func TestCloseShellEndsItAndLeavesTheAgent(t *testing.T) {
	t.Parallel()
	f := newShellFixture(t)
	ctx := context.Background()
	if _, _, err := f.shells.Open(ctx, "T1", 80, 24); err != nil {
		t.Fatal(err)
	}
	if err := f.shells.Close(ctx, "T1_shell"); err != nil {
		t.Fatal(err)
	}
	if f.tmux.sessionAlive("legato-T1_shell") {
		t.Fatal("shell still running")
	}
	if !f.tmux.sessionAlive("legato-T1") {
		t.Fatal("closing the shell stopped the agent")
	}
	if err := f.shells.Close(ctx, "T1"); !errors.Is(err, ErrShellNotOpen) {
		t.Fatalf("closing a shell that is not open: %v", err)
	}
}

// The shell is not an agent: it has no agent session or execution, so
// nothing that reads agents (work state, the stall clock, Attention, the
// Reeve, workflows and review loops) sees it, and the agent's own record is
// unchanged by it.
func TestAShellIsNoAgentToWhatReadsAgents(t *testing.T) {
	t.Parallel()
	f := newShellFixture(t)
	ctx := context.Background()
	before, err := f.db.GetAgentSessionInSlot(ctx, "T1", store.SlotMain)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.shells.Open(ctx, "T1", 80, 24); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.GetAgentSessionInSlot(ctx, "T1", SlotShell); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("shell recorded as an agent session: %v", err)
	}
	sessions, err := f.db.ListAgentSessions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].Slot != store.SlotMain {
		t.Fatalf("agent sessions = %+v, want the agent's alone", sessions)
	}
	after, _ := f.db.GetAgentSessionInSlot(ctx, "T1", store.SlotMain)
	if after.ExecutionID != before.ExecutionID || after.WorkingDir != before.WorkingDir || after.Sandboxed != before.Sandboxed {
		t.Fatalf("the agent changed: %+v -> %+v", before, after)
	}
	agents, err := f.agents.ListAgents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(agents) != 1 {
		t.Fatalf("ListAgents = %d agents, want the agent alone", len(agents))
	}
	stored, err := StoredAgents(ctx, f.db, false)
	if err != nil || len(stored) != 1 {
		t.Fatalf("StoredAgents = %+v, %v", stored, err)
	}
	reader := &workFactsReader{db: f.db}
	if err := reader.readSessions(ctx, nil); err != nil {
		t.Fatal(err)
	}
	for _, s := range reader.sessions.all {
		if s.TmuxSession == "legato-T1_shell" {
			t.Fatal("the work state reads the shell")
		}
	}
	// Reconciling and sweeping agents leave it alone.
	if err := f.agents.ReconcileSessions(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.agents.(*agentService).SweepInterruptedAgents(ctx); err != nil {
		t.Fatal(err)
	}
	if !f.tmux.sessionAlive("legato-T1_shell") {
		t.Fatal("reconciling agents ended the shell")
	}
}

// Only Legato's shells run in the shell slot: no agent is started there.
func TestNoAgentStartsInTheShellSlot(t *testing.T) {
	t.Parallel()
	f := newShellFixture(t)
	err := f.agents.SpawnAgent(context.Background(), "T1", 80, 24, AgentSpawnOptions{Slot: SlotShell, WorkingDir: f.dir})
	if err == nil {
		t.Fatal("an agent started in the shell slot")
	}
	if f.tmux.sessionAlive("legato-T1_shell") {
		t.Fatal("a session was made for it")
	}
}

func TestIsOperatorShell(t *testing.T) {
	t.Parallel()
	for id, want := range map[string]bool{"T1_shell": true, "T1": false, "T1_reviewer": false, "shell": false} {
		if got := IsOperatorShell(id); got != want {
			t.Errorf("IsOperatorShell(%q) = %v, want %v", id, got, want)
		}
	}
}

// The operator's keys from the web UI (its key row, its message box) reach
// the shell through tmux's delivery guard, which refuses any other session
// that is not a running agent's.
func TestTheDeliveryGuardLetsTheOperatorTypeIntoTheShell(t *testing.T) {
	t.Parallel()
	f := newShellFixture(t)
	if _, _, err := f.shells.Open(context.Background(), "T1", 80, 24); err != nil {
		t.Fatal(err)
	}
	guard := f.agents.(*agentService)
	if err := guard.verifyPaneCommand("legato-T1_shell", "nvim"); err != nil {
		t.Fatalf("the operator's keys were refused: %v", err)
	}
	if err := guard.verifyPaneCommand("legato-T9_other", "zsh"); err == nil {
		t.Fatal("a session with no agent took keys")
	}
}
