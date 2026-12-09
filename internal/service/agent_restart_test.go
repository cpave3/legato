package service

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/hooks"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// restartFixture is an agent service with a Claude Code adapter over a mock
// tmux and a real store.
type restartFixture struct {
	svc   AgentService
	store *store.Store
	tmux  *mockTmux
	bus   *recordingPublisher
}

func newRestartFixture(t *testing.T) restartFixture {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	s, err := storetest.Open(t, filepath.Join(t.TempDir(), "restart.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	mt := newMockTmux()
	bus := &recordingPublisher{}
	svc := NewAgentService(s, mt, t.TempDir(), AgentServiceOptions{
		Adapter: hooks.NewClaudeCodeAdapter("legato"), DisablePeerAwareness: true, BriefKickoffDelay: time.Millisecond, EventBus: bus,
	})
	svc.(*agentService).nativeBindTimeout = time.Millisecond
	// Runs before the store closes: a delivery still writing to it would
	// leave a journal file in the folder TempDir is removing.
	t.Cleanup(svc.(*agentService).waitLaunchDeliveries)
	return restartFixture{svc: svc, store: s, tmux: mt, bus: bus}
}

// reportConversation records the conversation the running agent of taskID
// reported, as its bridge does.
func (f restartFixture) reportConversation(t *testing.T, taskID, cwd string) {
	t.Helper()
	ctx := context.Background()
	session, err := f.store.GetAgentSessionByTaskID(ctx, taskID)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := f.store.ExecutionAccount(ctx, session.ExecutionID)
	if err != nil || identity == nil {
		t.Fatalf("missing launch identity: %v", err)
	}
	if _, err := f.store.RecordTaskNativeSession(ctx, taskID, session.ID, session.ExecutionID, "claude-code", "conversation-1", cwd, identity.ConfigDir); err != nil {
		t.Fatal(err)
	}
}

// lastLaunch is the last launch command sent to a task's session. Legato's
// own messages (a reload note, say) can be sent after it, so they are
// skipped.
func (f restartFixture) lastLaunch(t *testing.T, taskID string) string {
	t.Helper()
	lines := f.tmux.sentLinesFor("legato-" + taskID)
	for i := len(lines) - 1; i >= 0; i-- {
		if !strings.HasPrefix(lines[i], "[legato ") {
			return lines[i]
		}
	}
	t.Fatal("nothing was launched")
	return ""
}

func TestRestartAgentStartsItAgainResumingItsConversation(t *testing.T) {
	f := newRestartFixture(t)
	ctx := context.Background()
	createTask(t, f.store, "task-r")
	cwd := t.TempDir()
	if err := f.svc.SpawnAgent(ctx, "task-r", 0, 0, AgentSpawnOptions{AgentKind: "claude-code", WorkingDir: cwd}); err != nil {
		t.Fatal(err)
	}
	before, _ := f.store.GetAgentSessionByTaskID(ctx, "task-r")
	f.reportConversation(t, "task-r", cwd)

	if err := f.svc.(AgentRestarter).RestartAgent(ctx, "task-r", nil); err != nil {
		t.Fatal(err)
	}

	// The asynchronous reload notice may already follow the launch command.
	sentLineEventually(t, f.tmux, "task-r", "[legato reloaded] ")
	sentLineEventually(t, f.tmux, "task-r", "env -u CLAUDE_CONFIG_DIR claude --resume conversation-1")
	after, err := f.store.GetAgentSessionByTaskID(ctx, "task-r")
	if err != nil || after.ExecutionID == before.ExecutionID {
		t.Fatalf("session after restart = %#v, %v; want a new execution", after, err)
	}
	execution, err := f.store.GetExecution(ctx, after.ExecutionID)
	if err != nil || execution.WorkingDir != cwd {
		t.Fatalf("execution = %#v, %v; want working dir %s", execution, err, cwd)
	}
	old, err := f.store.GetExecution(ctx, before.ExecutionID)
	if err != nil || old.Status != store.ExecutionCancelled {
		t.Fatalf("old execution = %#v, %v; want it cancelled", old, err)
	}
}

// A restarted agent has not ended, so nothing that acts on an agent ending
// (a workflow waiting for it, a swarm conductor) hears that it died.
func TestRestartAgentDoesNotAnnounceThatTheAgentDied(t *testing.T) {
	f := newRestartFixture(t)
	ctx := context.Background()
	createTask(t, f.store, "task-r")
	cwd := t.TempDir()
	if err := f.svc.SpawnAgent(ctx, "task-r", 0, 0, AgentSpawnOptions{AgentKind: "claude-code", WorkingDir: cwd}); err != nil {
		t.Fatal(err)
	}
	f.reportConversation(t, "task-r", cwd)

	if err := f.svc.(AgentRestarter).RestartAgent(ctx, "task-r", nil); err != nil {
		t.Fatal(err)
	}

	if len(f.bus.calls) != 0 {
		t.Fatalf("died events = %v, want none for a restart", f.bus.calls)
	}
	if len(f.bus.starts) != 2 {
		t.Fatalf("started events = %v, want one for the start and one for the restart", f.bus.starts)
	}
}

func TestRestartAgentResumesAnEphemeralAgentsConversation(t *testing.T) {
	f := newRestartFixture(t)
	ctx := context.Background()
	cwd := t.TempDir()
	if err := f.svc.SpawnEphemeralAgent(ctx, "scratch", 0, 0, AgentSpawnOptions{AgentKind: "claude-code", WorkingDir: cwd}); err != nil {
		t.Fatal(err)
	}
	agents, err := f.svc.ListAgents(ctx)
	if err != nil || len(agents) != 1 {
		t.Fatalf("agents = %v, %v", agents, err)
	}
	taskID := agents[0].TaskID
	f.reportConversation(t, taskID, cwd)

	if err := f.svc.(AgentRestarter).RestartAgent(ctx, taskID, nil); err != nil {
		t.Fatal(err)
	}

	sentLineEventually(t, f.tmux, taskID, "env -u CLAUDE_CONFIG_DIR claude --resume conversation-1")
	if env := f.tmux.envVarsFor("legato-" + taskID); env["LEGATO_TASK_EPHEMERAL"] != "1" {
		t.Fatalf("restarted agent is no longer ephemeral: %v", env)
	}
}

func TestRestartAgentLeavesAnAgentItCannotRestartRunning(t *testing.T) {
	for _, why := range []string{"no conversation reported yet", "swarm worker"} {
		t.Run(why, func(t *testing.T) {
			f := newRestartFixture(t)
			ctx := context.Background()
			createTask(t, f.store, "task-r")
			opt := AgentSpawnOptions{AgentKind: "claude-code", WorkingDir: t.TempDir()}
			if why == "swarm worker" {
				createTask(t, f.store, "parent")
				opt.ParentTaskID, opt.Role = "parent", "backend"
			}
			if err := f.svc.SpawnAgent(ctx, "task-r", 0, 0, opt); err != nil {
				t.Fatal(err)
			}
			before, _ := f.store.GetAgentSessionByTaskID(ctx, "task-r")

			err := f.svc.(AgentRestarter).RestartAgent(ctx, "task-r", nil)

			if !errors.Is(err, ErrAgentNotRestartable) {
				t.Fatalf("err = %v, want ErrAgentNotRestartable", err)
			}
			after, err := f.store.GetAgentSessionByTaskID(ctx, "task-r")
			if err != nil || after.ExecutionID != before.ExecutionID || !f.tmux.sessionAlive("legato-task-r") {
				t.Fatalf("agent after a refused restart = %#v, %v; want it still running", after, err)
			}
		})
	}
}

func TestRestartAgentResumesAChimeraAgentsOwnSession(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	s, err := storetest.Open(t, filepath.Join(t.TempDir(), "restart.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	mt := newMockTmux()
	svc := NewAgentService(s, mt, t.TempDir(), AgentServiceOptions{Adapter: hooks.NewChimeraAdapter("legato"), DisablePeerAwareness: true, BriefKickoffDelay: time.Millisecond})
	ctx := context.Background()
	if err := svc.SpawnEphemeralAgent(ctx, "scratch", 0, 0, AgentSpawnOptions{AgentKind: "chimera", WorkingDir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	agents, _ := svc.ListAgents(ctx)
	taskID := agents[0].TaskID
	if err := s.UpdateChimeraDiscovery(ctx, taskID, "chimera-session-7", "http://127.0.0.1:1"); err != nil {
		t.Fatal(err)
	}

	if err := svc.(AgentRestarter).RestartAgent(ctx, taskID, nil); err != nil {
		t.Fatal(err)
	}

	lines := mt.sentLinesFor("legato-" + taskID)
	if launch := lines[len(lines)-1]; !strings.Contains(launch, "chimera --session 'chimera-session-7'") && !strings.Contains(launch, "chimera --session chimera-session-7") {
		t.Fatalf("launch = %q, want chimera --session chimera-session-7", launch)
	}
}

// With Legato's sandbox off there is no sandbox to put an agent back in, so
// switching is refused and the agent keeps running.
func TestSwitchingTheSandboxWhenItIsOffLeavesTheAgentRunning(t *testing.T) {
	f := newRestartFixture(t)
	ctx := context.Background()
	createTask(t, f.store, "task-r")
	cwd := t.TempDir()
	if err := f.svc.SpawnAgent(ctx, "task-r", 0, 0, AgentSpawnOptions{AgentKind: "claude-code", WorkingDir: cwd}); err != nil {
		t.Fatal(err)
	}
	f.reportConversation(t, "task-r", cwd)
	before, _ := f.store.GetAgentSessionByTaskID(ctx, "task-r")

	_, err := f.svc.(SandboxSwitcher).RestartAgentSwitchingSandbox(ctx, "task-r", nil)

	if err == nil || !strings.Contains(err.Error(), "sandbox is off") {
		t.Fatalf("err = %v, want the sandbox is off", err)
	}
	after, err := f.store.GetAgentSessionByTaskID(ctx, "task-r")
	if err != nil || after.ExecutionID != before.ExecutionID || !f.tmux.sessionAlive("legato-task-r") {
		t.Fatalf("agent after a refused switch = %#v, %v; want it still running", after, err)
	}
}

// sentLineEventually waits for a line typed into a task's session that opens
// with prefix: a launch message is sent after the launch returns.
func sentLineEventually(t *testing.T, mt *mockTmux, taskID, prefix string) string {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		lines := mt.sentLinesFor("legato-" + taskID)
		for _, line := range lines {
			if strings.HasPrefix(line, prefix) {
				return line
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("lines = %q, want one that opens with %q", lines, prefix)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRestartAgentTellsTheAgentItWasReloaded(t *testing.T) {
	f := newRestartFixture(t)
	ctx := context.Background()
	createTask(t, f.store, "task-r")
	cwd := t.TempDir()
	if err := f.svc.SpawnAgent(ctx, "task-r", 0, 0, AgentSpawnOptions{AgentKind: "claude-code", WorkingDir: cwd}); err != nil {
		t.Fatal(err)
	}
	f.reportConversation(t, "task-r", cwd)

	if err := f.svc.(AgentRestarter).RestartAgent(ctx, "task-r", nil); err != nil {
		t.Fatal(err)
	}

	// The tag is what makes the conversation draw it as Legato's message.
	sentLineEventually(t, f.tmux, "task-r", "[legato reloaded] ")
}

// LEG-1035: a reload of an agent of its own whose new agent cannot start
// keeps it interrupted, to resume, rather than gone.
func TestAReloadThatCannotStartKeepsTheAgentInterrupted(t *testing.T) {
	f := newRestartFixture(t)
	ctx := context.Background()
	f.reportedAgent(t, "task-r")
	f.tmux.mu.Lock()
	f.tmux.runInPaneErr = errors.New("tmux respawn-pane: lost server")
	f.tmux.mu.Unlock()

	if err := f.svc.(AgentRestarter).RestartAgent(ctx, "task-r", nil); err == nil || !strings.Contains(err.Error(), "lost server") {
		t.Fatalf("err = %v; want why", err)
	}
	if interrupted := f.onlyInterrupted(t, "task-r"); !interrupted.Resumable {
		t.Fatalf("interrupted = %+v; want it resumable", interrupted)
	}
	f.tmux.mu.Lock()
	f.tmux.runInPaneErr = nil
	f.tmux.mu.Unlock()
	if err := f.svc.(InterruptedAgents).ResumeInterruptedAgent(ctx, "task-r", false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.GetAgentSessionByTaskID(ctx, "task-r"); err != nil {
		t.Fatalf("after resume: %v", err)
	}
}
