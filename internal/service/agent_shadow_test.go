package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/engram"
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
		"an engram, no copies": func(o *AgentSpawnOptions) { o.Engram = "elephant" },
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

// fakeEngramHomes are the trials' engram copies: each run's copy, or an
// error for a run with none.
type fakeEngramHomes map[string]string

func (f fakeEngramHomes) EngramHomeForRun(_ context.Context, runID string) (string, error) {
	if home, ok := f[runID]; ok {
		return home, nil
	}
	return "", errors.New("no copy")
}

// A trial's engram boots only in its trial's copy (LEG-922): never in the
// operator's store, never when the copy cannot be found, and it is never
// issued there.
func TestATrialsEngramBootsOnlyInItsTrialsCopy(t *testing.T) {
	ctx := context.Background()
	for _, mark := range []string{store.ExecutionEvalShadow, store.ExecutionEvalTrial} {
		backend := &fakeBackend{}
		svc, _ := shadowService(t, backend)
		// The copy is in the data folder, where the sandbox shows it alone.
		base := &svc.(*agentService).sandbox.Base
		// Its parent is forbidden: keep it apart from the home.
		base.RuntimeDir = filepath.Join(t.TempDir(), "run", "legato")
		dataDir := base.Home + "-data"
		base.DataDir = dataDir
		copyHome := filepath.Join(dataDir, EvalEngramCopiesFolder, "et-1")
		if err := os.MkdirAll(copyHome, 0o700); err != nil {
			t.Fatal(err)
		}
		cli := &fakeEngramCLI{where: testWhere, ids: []engram.Identity{{Name: "mneme"}}, boot: engram.BootResult{Packet: "# mneme\n"}}
		engrams, _ := bootService(cli)
		svc.(interface{ SetEngrams(AgentEngrams) }).SetEngrams(engrams)
		opts := shadowOptions(t.TempDir())
		if mark == store.ExecutionEvalTrial {
			opts = AgentSpawnOptions{Start: StartWorkflow, WorkingDir: t.TempDir(), EvalMark: mark, Unattended: true}
		}
		opts.Engram, opts.WorkflowRunID = "mneme", "wr-1"

		// No copies here: refused.
		if err := svc.SpawnAgent(ctx, "task-1", 0, 0, opts); err == nil {
			t.Fatalf("%s: a trial's engram started with no copy to boot in", mark)
		}
		homes := fakeEngramHomes{"wr-other": copyHome}
		svc.(interface{ SetEvalEngrams(EvalEngramHomes) }).SetEvalEngrams(homes)
		if err := svc.SpawnAgent(ctx, "task-1", 0, 0, opts); err == nil {
			t.Fatalf("%s: a trial's engram started with no copy of its run", mark)
		}
		seeded := opts
		seeded.EngramSeed, homes["wr-1"] = "be someone", copyHome
		if err := svc.SpawnAgent(ctx, "task-1", 0, 0, seeded); err == nil {
			t.Fatalf("%s: a trial's engram was issued", mark)
		}
		if cli.boots != 0 {
			t.Fatalf("%s: engram booted %d times before a spawn was allowed", mark, cli.boots)
		}
		// Asked for the operator's store, it boots in the copy all the same.
		opts.EngramHome = ""
		if err := svc.SpawnAgent(ctx, "task-1", 0, 0, opts); err != nil {
			t.Fatalf("%s: %v", mark, err)
		}
		if cli.boots != 1 || cli.home != copyHome {
			t.Fatalf("%s: booted %d times in store %q, want once in the copy %q", mark, cli.boots, cli.home, copyHome)
		}
		if got := mounted(backend.plans[len(backend.plans)-1])[copyHome]; got.Kind != sandbox.ReadWrite {
			t.Fatalf("%s: the copy is mounted %+v", mark, got)
		}
		_ = svc.KillAgent(ctx, "task-1")
	}
}
