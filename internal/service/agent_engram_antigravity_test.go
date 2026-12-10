package service

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/engram"
	"github.com/cpave3/legato/internal/engine/hooks"
	"github.com/cpave3/legato/internal/storetest"
)

// newAntigravityEngramFixture is the engram spawn fixture with Legato's
// real Antigravity adapter, so the launch line is the one agy gets.
func newAntigravityEngramFixture(t *testing.T) *engramSpawnFixture {
	t.Helper()
	s, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	mt := newMockTmux()
	svc := NewAgentService(s, mt, t.TempDir(), AgentServiceOptions{Adapter: hooks.NewAntigravityAdapter("/opt/legato", "agy")})
	cli := &fakeEngramCLI{where: testWhere, ids: []engram.Identity{{Name: "mneme"}}, boot: engram.BootResult{Packet: "# mneme\nIssued identity: keeper of notes\n"}}
	engrams, _ := bootService(cli)
	svc.(interface{ SetEngrams(AgentEngrams) }).SetEngrams(engrams)
	createTask(t, s, "task-1")
	return &engramSpawnFixture{store: s, tmux: mt, cli: cli, svc: svc}
}

func (f *engramSpawnFixture) launchLine(t *testing.T) string {
	t.Helper()
	lines := f.tmux.shellCommandsFor("legato-task-1")
	if len(lines) == 0 {
		t.Fatal("nothing was launched")
	}
	return lines[len(lines)-1]
}

// Not parallel: it reads the agent's prompt file in the shared home.
func TestAnAntigravityAgentStartsAsAnEngram(t *testing.T) {
	f := newAntigravityEngramFixture(t)
	var report SpawnReport
	ctx := WithSpawnReport(context.Background(), &report)
	if err := f.svc.SpawnAgent(ctx, "task-1", 0, 0, AgentSpawnOptions{AgentKind: "antigravity", Engram: "mneme"}); err != nil {
		t.Fatal(err)
	}
	exec := f.execution(t)
	env := f.tmux.envVarsFor("legato-task-1")
	for k, v := range map[string]string{
		"ENGRAM_IDENTITY": "mneme", "ENGRAM_HOME": testWhere.Store.Root, "ENGRAM_SESSION": exec,
		"ENGRAM_HARNESS": "antigravity", "LEGATO_EXECUTION_ID": exec,
	} {
		if env[k] != v {
			t.Errorf("session env %s = %q, want %q", k, env[k], v)
		}
	}
	prompt := f.prompt(t)
	if !strings.HasPrefix(prompt, "You are running as the engram mneme.") || !strings.Contains(prompt, "<engram-boot name=\"mneme\">\n# mneme\n") {
		t.Fatalf("the launch prompt does not open with the packet:\n%s", prompt)
	}
	// The bridge gives agy the launch prompt as its system prompt.
	if line := f.launchLine(t); !strings.Contains(line, `--system-prompt-file "$LEGATO_ROLE_PROMPT_FILE"`) {
		t.Fatalf("the launch does not give agy the prompt: %s", line)
	}
	if report.Engram != "mneme" || report.EngramWarning != "" {
		t.Fatalf("report = %+v", report)
	}
}

// Not parallel: it reads the agent's prompt file in the shared home.
func TestAResumedAntigravityAgentKeepsItsEngramSessionWithoutAPacket(t *testing.T) {
	f := newAntigravityEngramFixture(t)
	ctx := context.Background()
	cwd := t.TempDir()
	if err := f.svc.SpawnAgent(ctx, "task-1", 0, 0, AgentSpawnOptions{AgentKind: "antigravity", WorkingDir: cwd}); err != nil {
		t.Fatal(err)
	}
	session, err := f.store.GetAgentSessionByTaskID(ctx, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.RecordTaskNativeSession(ctx, "task-1", session.ID, session.ExecutionID, "antigravity", "agy-1", cwd, ""); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.KillAgent(ctx, "task-1"); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.SpawnAgent(ctx, "task-1", 0, 0, AgentSpawnOptions{AgentKind: "antigravity", WorkingDir: cwd, Engram: "mneme", EngramSession: "ex-first", SessionPolicy: "resume", ResumeSessionID: "agy-1"}); err != nil {
		t.Fatal(err)
	}
	env := f.tmux.envVarsFor("legato-task-1")
	if env["ENGRAM_SESSION"] != "ex-first" || env["ENGRAM_IDENTITY"] != "mneme" {
		t.Fatalf("resumed env = %v", env)
	}
	if f.cli.boots != 0 || strings.Contains(f.prompt(t), "engram-boot") {
		t.Fatal("a resumed conversation was booted again")
	}
	if line := f.launchLine(t); strings.Contains(line, "--system-prompt-file") {
		t.Fatalf("a resume gave agy a system prompt: %s", line)
	}
}

// Not parallel: it reads the agent's prompt file in the shared home.
func TestAnAntigravityAgentWhoseEngramFailsToBootStartsWithoutIt(t *testing.T) {
	f := newAntigravityEngramFixture(t)
	f.cli.bootErr = &engram.Error{Code: 1, Message: "disk is full"}
	var report SpawnReport
	ctx := WithSpawnReport(context.Background(), &report)
	if err := f.svc.SpawnAgent(ctx, "task-1", 0, 0, AgentSpawnOptions{AgentKind: "antigravity", Engram: "mneme"}); err != nil {
		t.Fatalf("a failed boot stopped the spawn: %v", err)
	}
	for k := range f.tmux.envVarsFor("legato-task-1") {
		if strings.HasPrefix(k, "ENGRAM_") {
			t.Errorf("an agent whose engram did not boot has %s", k)
		}
	}
	if prompt := f.prompt(t); strings.Contains(prompt, "engram-boot") {
		t.Fatalf("the launch prompt has a packet:\n%s", prompt)
	}
	if !strings.Contains(report.EngramWarning, "disk is full") {
		t.Fatalf("report = %+v", report)
	}
}

func TestStoppingAnAntigravityEngramAgentEndsItsSession(t *testing.T) {
	t.Parallel()
	f := newAntigravityEngramFixture(t)
	ctx := context.Background()
	if err := f.svc.SpawnAgent(ctx, "task-1", 0, 0, AgentSpawnOptions{AgentKind: "antigravity", Engram: "mneme"}); err != nil {
		t.Fatal(err)
	}
	exec := f.execution(t)
	if err := f.svc.KillAgent(ctx, "task-1"); err != nil {
		t.Fatal(err)
	}
	if len(f.cli.ended) != 1 || envOf(f.cli.ended[0])["ENGRAM_SESSION"] != exec {
		t.Fatalf("ended %v", f.cli.ended)
	}
}

func TestAToolThatTakesNoEngramStartsWithoutOneAndSaysWhy(t *testing.T) {
	t.Parallel()
	f := newEngramSpawnFixture(t, "shell-tool")
	f.svc = NewAgentService(f.store, f.tmux, t.TempDir(), AgentServiceOptions{Adapter: &fakeAdapter{name: "shell-tool", noEngram: true}})
	engrams, _ := bootService(f.cli)
	f.svc.(interface{ SetEngrams(AgentEngrams) }).SetEngrams(engrams)
	var report SpawnReport
	ctx := WithSpawnReport(context.Background(), &report)
	if err := f.svc.SpawnAgent(ctx, "task-1", 0, 0, AgentSpawnOptions{Engram: "mneme"}); err != nil {
		t.Fatal(err)
	}
	if f.cli.boots != 0 {
		t.Fatal("an engram booted for a tool that takes none")
	}
	if !strings.Contains(report.EngramWarning, "shell-tool agents cannot be started as an engram") {
		t.Fatalf("report = %+v", report)
	}
}

func TestEngramAgentKindsAreTheAdaptersThatTakeOne(t *testing.T) {
	t.Parallel()
	s := storetest.New(t)
	adapters := map[string]AIToolAdapter{}
	for _, adapter := range []AIToolAdapter{hooks.NewAntigravityAdapter("/opt/legato", "agy"), hooks.NewClaudeCodeAdapter("/opt/legato"), hooks.NewCodexAdapter("/opt/legato"), hooks.NewChimeraAdapter("/opt/legato"), &hooks.StaccatoAdapter{}} {
		adapters[adapter.Name()] = adapter
	}
	svc := NewAgentService(s, newMockTmux(), t.TempDir(), AgentServiceOptions{Adapters: adapters})
	got := strings.Join(svc.(interface{ EngramAgentKinds() []string }).EngramAgentKinds(), ",")
	if got != "antigravity,chimera,claude-code,codex" {
		t.Fatalf("EngramAgentKinds = %s", got)
	}
}
