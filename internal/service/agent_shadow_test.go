package service

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/sandbox"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// shadowService is an agent service in Legato's sandbox whose tool can turn
// its prompts off, as a shadow's agent needs.
func shadowService(t *testing.T, backend *fakeBackend) (AgentService, *store.Store) {
	t.Helper()
	s, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	var settings *SandboxSettings
	if backend != nil {
		settings = &SandboxSettings{Backend: backend, Base: SandboxPlanInput{Home: t.TempDir(), DefaultMounts: true}}
	}
	svc := NewAgentService(s, newMockTmux(), t.TempDir(), AgentServiceOptions{
		Adapter: promptsOffAdapter{&fakeAdapter{name: "claude-code", launchFn: func(map[string]string, string, string, string) string { return "fake-tool" }}},
		Sandbox: settings,
	})
	svc.(interface{ SetBrokerEnv(SessionEnvProvider) }).SetBrokerEnv(testBrokerEnv(t))
	createTask(t, s, "task-1")
	return svc, s
}

// shadowOptions start a shadow run's agent (LEG-921): unattended, on a
// read-only, throwaway checkout, its execution marked shadow.
func shadowOptions(dir string) AgentSpawnOptions {
	return AgentSpawnOptions{Start: StartWorkflow, WorkingDir: dir, Unattended: true, ReadOnlyCheckout: true, ThrowawayCheckout: true,
		EvalMark: store.ExecutionEvalShadow}
}

// A shadow's agent starts in the sandbox on a checkout it cannot change,
// and its execution is marked shadow and read-only, which the broker, the
// host broker and Legato's MCP server read.
func TestAShadowsAgentStartsReadOnlyAndMarkedShadow(t *testing.T) {
	backend := &fakeBackend{}
	svc, s := shadowService(t, backend)
	dir := t.TempDir()
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0, shadowOptions(dir)); err != nil {
		t.Fatal(err)
	}
	session, err := svc.GetAgentSession(context.Background(), "task-1")
	if err != nil || !session.Sandboxed {
		t.Fatalf("session = %+v, %v", session, err)
	}
	ctx := context.Background()
	if mark, err := s.ExecutionEvalMark(ctx, session.ExecutionID); err != nil || mark != store.ExecutionEvalShadow {
		t.Fatalf("eval mark = %q, %v", mark, err)
	}
	if readOnly, err := s.ExecutionReadOnly(ctx, session.ExecutionID); err != nil || !readOnly {
		t.Fatalf("read-only = %v, %v", readOnly, err)
	}
	if len(backend.plans) != 1 {
		t.Fatalf("plans = %d", len(backend.plans))
	}
	if m, ok := mounted(backend.plans[0])[dir]; !ok || m.Kind == sandbox.ReadWrite {
		t.Fatalf("the checkout is mounted %+v; want it read-only or beneath a throwaway layer", m)
	}
}

// A shadow's agent fails closed: anything that would let it change what is
// real, be watched, or be asked is refused before it starts.
func TestAShadowSpawnIsRefusedWhatItCannotBeGiven(t *testing.T) {
	svc, s := shadowService(t, &fakeBackend{})
	for name, change := range map[string]func(*AgentSpawnOptions){
		"a writable checkout":  func(o *AgentSpawnOptions) { o.ReadOnlyCheckout = false },
		"a kept checkout":      func(o *AgentSpawnOptions) { o.ThrowawayCheckout = false },
		"an operator watching": func(o *AgentSpawnOptions) { o.Unattended = false },
		"an engram":            func(o *AgentSpawnOptions) { o.Engram = "elephant" },
		"a resumed session":    func(o *AgentSpawnOptions) { o.SessionPolicy = "resume" },
		"an unknown mark":      func(o *AgentSpawnOptions) { o.EvalMark = "judge" },
	} {
		opts := shadowOptions(t.TempDir())
		change(&opts)
		if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0, opts); err == nil {
			t.Errorf("a shadow spawn with %s was started", name)
			_ = svc.KillAgent(context.Background(), "task-1")
		}
	}
	if _, err := s.GetRunningAgentSession(context.Background(), "task-1", ""); err == nil {
		t.Fatal("a refused shadow spawn left an agent running")
	}
}

// A trial's agent, shadow or pure, runs only in Legato's sandbox.
func TestATrialsAgentIsRefusedWithoutTheSandbox(t *testing.T) {
	svc, _ := shadowService(t, nil)
	for _, opts := range []AgentSpawnOptions{shadowOptions(t.TempDir()), {Start: StartWorkflow, EvalMark: store.ExecutionEvalTrial}} {
		err := svc.SpawnAgent(context.Background(), "task-1", 0, 0, opts)
		if err == nil || !strings.Contains(err.Error(), "sandbox") {
			t.Errorf("%s spawn: err = %v", opts.EvalMark, err)
		}
	}
}
