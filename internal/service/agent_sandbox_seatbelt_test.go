package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/sandbox"
)

// keychainBackend is a fake Seatbelt: it hides the keychain, writes its
// own launcher file and names its paths as the agent sees them.
type keychainBackend struct {
	fakeBackend
	files map[string][]string
}

func (k *keychainBackend) Name() string        { return "seatbelt" }
func (k *keychainBackend) HidesKeychain() bool { return true }
func (k *keychainBackend) AgentView(plan sandbox.Plan) sandbox.Plan {
	plan.Chdir = "/the/agents/view"
	return plan
}
func (k *keychainBackend) ArgsFileCommand(args []string, file string) (string, error) {
	if k.files == nil {
		k.files = map[string][]string{}
	}
	k.files[file] = args
	return "/bin/sh " + file, os.WriteFile(file, []byte(strings.Join(args, "\n")), 0o600)
}

func TestASandboxedClaudeAgentWithoutTheKeychainNeedsAToken(t *testing.T) {
	backend := &keychainBackend{}
	svc, s, mt := sandboxedService(t, &backend.fakeBackend, func(settings *SandboxSettings) { settings.Backend = backend })
	createTask(t, s, "task-1")
	err := svc.SpawnAgent(context.Background(), "task-1", 0, 0)
	if !errors.Is(err, ErrSandboxClaudeLogin) || !strings.Contains(err.Error(), "claude setup-token") {
		t.Fatalf("err = %v, want the way to give Claude Code a token", err)
	}
	if len(mt.sentLinesFor("legato-task-1")) != 0 {
		t.Fatal("a Claude Code agent that would start signed out was launched")
	}
}

func TestASandboxedClaudeAgentIsGivenItsTokenPrivately(t *testing.T) {
	backend := &keychainBackend{}
	var seenEnv map[string]string
	svc, s, mt := sandboxedService(t, &backend.fakeBackend, func(settings *SandboxSettings) {
		settings.Backend = backend
		settings.ClaudeToken = func(context.Context) (string, error) { return " sk-ant-oat01-secret\n", nil }
	})
	svc.(*agentService).adapter.(*fakeAdapter).launchFn = func(env map[string]string, _, _, _ string) string {
		seenEnv = env
		return "fake-tool"
	}
	createTask(t, s, "task-1")
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0); err != nil {
		t.Fatal(err)
	}
	if len(backend.plans) != 1 || backend.plans[0].Setenv["CLAUDE_CODE_OAUTH_TOKEN"] != "sk-ant-oat01-secret" {
		t.Fatalf("the plan's environment lacks the token: %+v", backend.plans)
	}
	lines := strings.Join(mt.sentLinesFor("legato-task-1"), "\n")
	if strings.Contains(lines, "sk-ant") {
		t.Fatal("the token was typed into the terminal")
	}
	if !strings.Contains(lines, "/bin/sh ") || !strings.Contains(lines, "seatbelt.args") {
		t.Fatalf("the backend's own launcher file is not what runs: %s", lines)
	}
	if seenEnv["LEGATO_SANDBOX_BACKEND"] != "seatbelt" {
		t.Fatalf("the adapter is not told which sandbox holds it: %v", seenEnv["LEGATO_SANDBOX_BACKEND"])
	}
}

func TestASandboxedClaudeAgentWithItsOwnLoginNeedsNoToken(t *testing.T) {
	backend := &keychainBackend{}
	t.Setenv("ANTHROPIC_API_KEY", "")
	svc, s, _ := sandboxedService(t, &backend.fakeBackend, func(settings *SandboxSettings) { settings.Backend = backend })
	createTask(t, s, "task-1")
	plan := sandbox.Plan{Setenv: map[string]string{}}
	settings := svc.(*agentService).sandbox
	if err := settings.sandboxClaudeLogin(context.Background(), "claude-code", map[string]string{"ANTHROPIC_API_KEY": "k"}, &plan, true); err != nil {
		t.Fatal(err)
	}
	if err := settings.sandboxClaudeLogin(context.Background(), "codex", map[string]string{}, &plan, true); err != nil {
		t.Fatalf("Codex keeps its login in a file: %v", err)
	}
	if len(plan.Setenv) != 0 {
		t.Fatalf("a token was added: %v", plan.Setenv)
	}
}

func TestBwrapNeedsNoClaudeToken(t *testing.T) {
	backend := &fakeBackend{}
	svc, s, _ := sandboxedService(t, backend)
	createTask(t, s, "task-1")
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0); err != nil {
		t.Fatalf("bwrap shows ~/.claude, where Claude Code keeps its Linux login: %v", err)
	}
	if _, ok := backend.plans[0].Setenv["CLAUDE_CODE_OAUTH_TOKEN"]; ok {
		t.Fatal("a token was given to an agent that has its login")
	}
}

// seatbeltViewBackend names paths as the real Seatbelt does.
type seatbeltViewBackend struct{ keychainBackend }

func (s *seatbeltViewBackend) AgentView(plan sandbox.Plan) sandbox.Plan {
	return sandbox.Seatbelt{}.AgentView(plan)
}

// Seatbelt does not move paths: the Docker proxy is told the paths the
// agent names, its scratch home among them, not bwrap's destinations.
func TestUnderSeatbeltDockersViewIsThePathsTheAgentNames(t *testing.T) {
	backend := &seatbeltViewBackend{}
	var docker *SandboxDocker
	svc, s, mt := sandboxedService(t, &backend.fakeBackend, func(settings *SandboxSettings) {
		settings.Backend = backend
		settings.ClaudeToken = func(context.Context) (string, error) { return "tok", nil }
		docker = &SandboxDocker{RuntimeDir: settings.Base.RuntimeDir, Cleaner: &fakeDockerCleaner{}}
		settings.Docker = docker
	})
	svc.(*agentService).docker = docker
	createTask(t, s, "task-1")
	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0, AgentSpawnOptions{WorkingDir: work}); err != nil {
		t.Fatal(err)
	}
	executionID := mt.envVars["legato-task-1"]["LEGATO_EXECUTION_ID"]
	view, err := docker.View(executionID)
	if err != nil {
		t.Fatal(err)
	}
	if host, readOnly, err := view.Resolve(work); err != nil || readOnly || host != work {
		t.Fatalf("the worktree in the proxy's view = %s, read-only %v, %v", host, readOnly, err)
	}
	// HOME inside is the scratch home with its links resolved.
	home, err := filepath.EvalSymlinks(backend.plans[0].HomeSource)
	if err != nil {
		t.Fatal(err)
	}
	if host, readOnly, err := view.Resolve(home); err != nil || readOnly || host != home {
		t.Fatalf("the agent's home (%s) in the proxy's view = %s, read-only %v, %v", home, host, readOnly, err)
	}
}
