package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/sandbox"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/storetest"
)

// fakeBackend renders a plan as one word per mount, so tests can read what
// the sandbox was given.
type fakeBackend struct {
	missing bool
	overlay bool
	plans   []sandbox.Plan
}

func (f *fakeBackend) SupportsOverlay() bool { return f.overlay }

func (f *fakeBackend) Name() string { return "fake" }
func (f *fakeBackend) Available() error {
	if f.missing {
		return errors.New("bwrap is not installed")
	}
	return nil
}
func (f *fakeBackend) Wrap(plan sandbox.Plan, command []string) ([]string, error) {
	f.plans = append(f.plans, plan)
	return append([]string{"SANDBOX", "--ro-bind", "/a path", "/a path", "--"}, command...), nil
}

func sandboxedService(t *testing.T, backend *fakeBackend, adjust ...func(*SandboxSettings)) (AgentService, *store.Store, *mockTmux) {
	t.Helper()
	s, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	mt := newMockTmux()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	settings := &SandboxSettings{Backend: backend, Base: SandboxPlanInput{Home: home, RuntimeDir: filepath.Join(t.TempDir(), "legato"), DefaultMounts: true}}
	for _, f := range adjust {
		f(settings)
	}
	svc := NewAgentService(s, mt, t.TempDir(), AgentServiceOptions{
		Adapters: map[string]AIToolAdapter{"chimera": &fakeAdapter{name: "chimera"}},
		Adapter: &fakeAdapter{name: "claude-code", launchFn: func(env map[string]string, _, _, _ string) string {
			if env["LEGATO_SANDBOXED"] == "1" {
				return "fake-tool --in-sandbox"
			}
			return "fake-tool"
		}},
		Sandbox: settings,
	})
	// As serve and the TUI give it; withoutBroker takes it away.
	svc.(interface{ SetBrokerEnv(SessionEnvProvider) }).SetBrokerEnv(testBrokerEnv(t))
	return svc, s, mt
}

func TestASandboxedSpawnWrapsTheLaunchCommand(t *testing.T) {
	backend := &fakeBackend{}
	svc, s, mt := sandboxedService(t, backend)
	createTask(t, s, "task-1")
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0); err != nil {
		t.Fatal(err)
	}
	// The sandbox's arguments are read from a file, so the typed line stays
	// short however many mounts there are.
	lines := mt.sentLinesFor("legato-task-1")
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "env -u CLAUDE_CONFIG_DIR SANDBOX --args 3 3<") || !strings.Contains(lines[0], "bwrap.args") || !strings.Contains(lines[0], " -- fake-tool --in-sandbox") {
		t.Fatalf("launch = %v", lines)
	}
	file := strings.TrimPrefix(strings.Split(lines[0], " -- ")[0], "env -u CLAUDE_CONFIG_DIR SANDBOX --args 3 3<")
	args, err := os.ReadFile(strings.Trim(file, "'"))
	if err != nil || string(args) != "--ro-bind\x00/a path\x00/a path\x00" {
		t.Fatalf("args file %s = %q, %v", file, args, err)
	}
	// The pane's own shell is the person's: it is not told it is sandboxed.
	if mt.envVarsFor("legato-task-1")["LEGATO_SANDBOXED"] != "" {
		t.Fatal("the host shell is marked sandboxed")
	}
	if len(backend.plans) != 1 || backend.plans[0].Setenv["LEGATO_SANDBOXED"] != "1" {
		t.Fatalf("plans = %+v", backend.plans)
	}
	session, _ := s.GetAgentSessionByTaskID(context.Background(), "task-1")
	if !session.Sandboxed {
		t.Fatal("the session is not recorded as sandboxed")
	}
}

func TestChimeraSpawnProtectsMissingModsAndHooks(t *testing.T) {
	for _, defaults := range []bool{true, false} {
		backend := &fakeBackend{}
		var home string
		svc, s, _ := sandboxedService(t, backend, func(settings *SandboxSettings) {
			home = settings.Base.Home
			settings.Base.DefaultMounts = defaults
		})
		createTask(t, s, "task-1")
		if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0, AgentSpawnOptions{AgentKind: "chimera"}); err != nil {
			t.Fatal(err)
		}
		if len(backend.plans) != 1 {
			t.Fatalf("plans = %v", backend.plans)
		}
		m := mounted(backend.plans[0])
		for _, name := range []string{"mods", "hooks"} {
			path := filepath.Join(home, ".chimera", name)
			if info, err := os.Lstat(path); err != nil || !info.IsDir() {
				t.Errorf("default_mounts=%v: %s is not a real directory: %v", defaults, path, err)
			}
			if got, ok := m[path]; !ok || got.Kind != sandbox.ReadOnly {
				t.Errorf("default_mounts=%v: %s mount = %+v (present %v), want read-only", defaults, path, got, ok)
			}
		}
		if got := m[filepath.Join(home, ".chimera")]; got.Kind != sandbox.ReadWrite {
			t.Errorf("Chimera state mount = %+v, want writable", got)
		}
	}
}

func TestChimeraSpawnRefusesSymlinkedProtectedDirectories(t *testing.T) {
	for _, name := range []string{"mods", "hooks"} {
		for _, dangling := range []bool{false, true} {
			for _, linkedRoot := range []bool{false, true} {
				backend := &fakeBackend{}
				var path, target string
				svc, s, mt := sandboxedService(t, backend, func(settings *SandboxSettings) {
					root := filepath.Join(settings.Base.Home, ".chimera")
					if linkedRoot {
						if err := os.Symlink(t.TempDir(), root); err != nil {
							t.Fatal(err)
						}
					} else if err := os.MkdirAll(root, 0o700); err != nil {
						t.Fatal(err)
					}
					path = filepath.Join(root, name)
					target = filepath.Join(t.TempDir(), "target")
					if !dangling {
						if err := os.Mkdir(target, 0o700); err != nil {
							t.Fatal(err)
						}
					}
					if err := os.Symlink(target, path); err != nil {
						t.Fatal(err)
					}
				})
				createTask(t, s, "task-1")
				err := svc.SpawnAgent(context.Background(), "task-1", 0, 0, AgentSpawnOptions{AgentKind: "chimera"})
				if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "symlink") || !strings.Contains(err.Error(), "real directory") {
					t.Fatalf("dangling=%v linkedRoot=%v: want actionable refusal of %s, got %v", dangling, linkedRoot, path, err)
				}
				if len(backend.plans) != 0 || mt.sessions["legato-task-1"] || len(mt.sentLinesFor("legato-task-1")) != 0 {
					t.Fatal("a refused sandbox launched an agent")
				}
				if dangling {
					if _, err := os.Lstat(target); !os.IsNotExist(err) {
						t.Fatalf("refused launch created symlink target: %v", err)
					}
				}
			}
		}
	}
}

func TestAnAgentCanBeSpawnedWithoutTheSandbox(t *testing.T) {
	backend := &fakeBackend{}
	svc, s, mt := sandboxedService(t, backend)
	createTask(t, s, "task-1")
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0, AgentSpawnOptions{Unsandboxed: true}); err != nil {
		t.Fatal(err)
	}
	if lines := mt.sentLinesFor("legato-task-1"); len(lines) == 0 || lines[0] != "env -u CLAUDE_CONFIG_DIR fake-tool" {
		t.Fatalf("launch = %v", lines)
	}
	session, _ := s.GetAgentSessionByTaskID(context.Background(), "task-1")
	if session.Sandboxed {
		t.Fatal("an unsandboxed session is recorded as sandboxed")
	}
}

func TestASwarmWorkerCannotLeaveTheSandbox(t *testing.T) {
	backend := &fakeBackend{}
	svc, s, mt := sandboxedService(t, backend)
	createTask(t, s, "parent")
	if err := svc.SpawnAgent(context.Background(), "st-1", 0, 0, AgentSpawnOptions{Unsandboxed: true, ParentTaskID: "parent", SubtaskID: "st-1", Role: "worker"}); err != nil {
		t.Fatal(err)
	}
	if lines := mt.sentLinesFor("legato-st-1"); len(lines) == 0 || !strings.HasPrefix(lines[0], "env -u CLAUDE_CONFIG_DIR SANDBOX") {
		t.Fatalf("launch = %v", lines)
	}
}

func TestASandboxedSpawnWithoutBwrapStopsBeforeTmux(t *testing.T) {
	svc, s, mt := sandboxedService(t, &fakeBackend{missing: true})
	createTask(t, s, "task-1")
	err := svc.SpawnAgent(context.Background(), "task-1", 0, 0)
	if err == nil || !strings.Contains(err.Error(), "bwrap") {
		t.Fatalf("err = %v", err)
	}
	if mt.sessions["legato-task-1"] {
		t.Fatal("a tmux session was made")
	}
}

func TestReloadingAnAgentKeepsItsSandboxChoice(t *testing.T) {
	backend := &fakeBackend{}
	svc, s, mt := sandboxedService(t, backend)
	createTask(t, s, "task-1")
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0, AgentSpawnOptions{Unsandboxed: true}); err != nil {
		t.Fatal(err)
	}
	// A conversation to resume, as a Claude Code session reports.
	running, _ := s.GetAgentSessionByTaskID(context.Background(), "task-1")
	execution, _ := s.GetExecution(context.Background(), running.ExecutionID)
	if _, err := s.RecordTaskNativeSession(context.Background(), "task-1", running.ID, running.ExecutionID, "claude-code", "conv-1", execution.WorkingDir, filepath.Join(os.Getenv("HOME"), ".claude")); err != nil {
		t.Fatal(err)
	}
	if err := svc.(AgentRestarter).RestartAgent(context.Background(), "task-1", nil); err != nil {
		t.Fatal(err)
	}
	session, _ := s.GetAgentSessionByTaskID(context.Background(), "task-1")
	if session.Sandboxed {
		t.Fatal("reloading moved an unsandboxed agent into the sandbox")
	}
	lines := mt.shellCommandsFor("legato-task-1")
	if len(lines) != 2 {
		t.Fatalf("want exactly two shell launches: %q", lines)
	}
	if !strings.HasPrefix(lines[1], "env -u CLAUDE_CONFIG_DIR fake-tool") {
		t.Fatalf("relaunched as %q", lines[len(lines)-1])
	}
}

func TestReloadingAnAgentWithoutTheSandboxTakesItOut(t *testing.T) {
	backend := &fakeBackend{}
	svc, s, mt := sandboxedService(t, backend)
	createTask(t, s, "task-1")
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0); err != nil {
		t.Fatal(err)
	}
	running, _ := s.GetAgentSessionByTaskID(context.Background(), "task-1")
	execution, _ := s.GetExecution(context.Background(), running.ExecutionID)
	if _, err := s.RecordTaskNativeSession(context.Background(), "task-1", running.ID, running.ExecutionID, "claude-code", "conv-1", execution.WorkingDir, filepath.Join(os.Getenv("HOME"), ".claude")); err != nil {
		t.Fatal(err)
	}
	sandboxed, err := svc.(SandboxSwitcher).RestartAgentSwitchingSandbox(context.Background(), "task-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	session, _ := s.GetAgentSessionByTaskID(context.Background(), "task-1")
	if sandboxed || session.Sandboxed {
		t.Fatalf("the agent is still sandboxed (said %v, recorded %v)", sandboxed, session.Sandboxed)
	}
	if session.StartKind != string(StartSandboxSwitch) {
		t.Errorf("started by %q, want %q", session.StartKind, StartSandboxSwitch)
	}
	lines := mt.shellCommandsFor("legato-task-1")
	if len(lines) != 2 {
		t.Fatalf("want exactly two shell launches: %q", lines)
	}
	if last := lines[1]; !strings.HasPrefix(last, "env -u CLAUDE_CONFIG_DIR fake-tool") {
		t.Fatalf("relaunched as %q", last)
	}
	if note := sentLineEventually(t, mt, "task-1", "[legato sandbox] "); !strings.Contains(note, "outside Legato's sandbox") {
		t.Fatalf("note = %q, want it to say the agent now runs outside the sandbox", note)
	}
}

func TestReloadingAnUnsandboxedAgentSwitchingTheSandboxPutsItBack(t *testing.T) {
	backend := &fakeBackend{}
	svc, s, mt := sandboxedService(t, backend)
	createTask(t, s, "task-1")
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0, AgentSpawnOptions{Unsandboxed: true}); err != nil {
		t.Fatal(err)
	}
	running, _ := s.GetAgentSessionByTaskID(context.Background(), "task-1")
	execution, _ := s.GetExecution(context.Background(), running.ExecutionID)
	if _, err := s.RecordTaskNativeSession(context.Background(), "task-1", running.ID, running.ExecutionID, "claude-code", "conv-1", execution.WorkingDir, filepath.Join(os.Getenv("HOME"), ".claude")); err != nil {
		t.Fatal(err)
	}
	sandboxed, err := svc.(SandboxSwitcher).RestartAgentSwitchingSandbox(context.Background(), "task-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	session, _ := s.GetAgentSessionByTaskID(context.Background(), "task-1")
	if !sandboxed || !session.Sandboxed {
		t.Fatalf("the agent is not back in the sandbox (said %v, recorded %v)", sandboxed, session.Sandboxed)
	}
	lines := mt.shellCommandsFor("legato-task-1")
	if len(lines) != 2 {
		t.Fatalf("want exactly two shell launches: %q", lines)
	}
	if last := lines[len(lines)-1]; !strings.HasPrefix(last, "env -u CLAUDE_CONFIG_DIR SANDBOX") {
		t.Fatalf("relaunched as %q", last)
	}
	if note := sentLineEventually(t, mt, "task-1", "[legato sandbox] "); !strings.Contains(note, "inside Legato's sandbox") {
		t.Fatalf("note = %q, want it to say the agent now runs inside the sandbox", note)
	}
}

func mountOf(plan sandbox.Plan, path string) (sandbox.Mount, bool) {
	for _, m := range plan.Mounts {
		if m.Path == path && m.Dest == "" {
			return m, true
		}
	}
	return sandbox.Mount{}, false
}

func TestAToolsStateFolderSetInTheEnvironmentIsMounted(t *testing.T) {
	state := filepath.Join(t.TempDir(), "claude-elsewhere")
	backend := &fakeBackend{}
	svc, s, _ := sandboxedService(t, backend)
	t.Setenv("CLAUDE_CONFIG_DIR", state)
	createTask(t, s, "task-1")
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0); err != nil {
		t.Fatal(err)
	}
	// The folder is made when it is missing, so what the tool writes there
	// lands on the host, not in the sandbox's empty home.
	if info, err := os.Stat(state); err != nil || !info.IsDir() {
		t.Fatalf("state folder: %v", err)
	}
	if m, ok := mountOf(backend.plans[0], state); !ok || m.Kind != sandbox.ReadWrite {
		t.Fatalf("mount of %s = %+v, %v", state, m, ok)
	}
}

func TestAResumedSessionsStorageFolderIsMounted(t *testing.T) {
	backend := &fakeBackend{}
	svc, s, _ := sandboxedService(t, backend)
	storage := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", storage)
	createTask(t, s, "task-1")
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0); err != nil {
		t.Fatal(err)
	}
	running, _ := s.GetAgentSessionByTaskID(context.Background(), "task-1")
	execution, _ := s.GetExecution(context.Background(), running.ExecutionID)
	if _, err := s.RecordTaskNativeSession(context.Background(), "task-1", running.ID, running.ExecutionID, "claude-code", "conv-1", execution.WorkingDir, storage); err != nil {
		t.Fatal(err)
	}
	if err := svc.(AgentRestarter).RestartAgent(context.Background(), "task-1", nil); err != nil {
		t.Fatal(err)
	}
	if m, ok := mountOf(backend.plans[len(backend.plans)-1], storage); !ok || m.Kind != sandbox.ReadWrite {
		t.Fatalf("mount of %s = %+v, %v", storage, m, ok)
	}
}

type fixedSessionEnv map[string]string

func (f fixedSessionEnv) SessionEnv(context.Context, string, string) (map[string]string, error) {
	return f, nil
}

func TestASandboxWithLegatosGHWrapperCoversEveryRealGH(t *testing.T) {
	cellar, bin := t.TempDir(), t.TempDir()
	realGH := filepath.Join(cellar, "gh")
	_ = os.WriteFile(realGH, []byte("#!/bin/sh\n"), 0o755)
	_ = os.Symlink(realGH, filepath.Join(bin, "gh"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	wrapperDir := filepath.Join(t.TempDir(), "legato-bin")
	backend := &fakeBackend{}
	svc, s, _ := sandboxedService(t, backend, func(settings *SandboxSettings) { settings.Base.CredentialWrapperDir = wrapperDir })
	_ = os.MkdirAll(wrapperDir, 0o700)
	_ = os.WriteFile(filepath.Join(wrapperDir, "gh"), []byte("#!/bin/sh\n"), 0o700)
	svc.(interface{ SetSessionEnv(SessionEnvProvider) }).SetSessionEnv(fixedSessionEnv{"PATH": wrapperDir + string(os.PathListSeparator) + os.Getenv("PATH"), "GH_TOKEN": GHSignedOut})
	createTask(t, s, "task-1")
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0); err != nil {
		t.Fatal(err)
	}
	plan := backend.plans[0]
	realMount := plan.Setenv["LEGATO_GH_REAL"]
	if realMount == "" {
		t.Fatal("LEGATO_GH_REAL is not set")
	}
	var covered, kept bool
	for _, m := range plan.Mounts {
		covered = covered || (m.Dest == realGH && m.Path == filepath.Join(wrapperDir, "gh"))
		kept = kept || (m.Dest == realMount && m.Path == realGH)
	}
	if !covered || !kept {
		t.Fatalf("covered=%v kept=%v mounts=%+v", covered, kept, plan.Mounts)
	}
}

func TestASandboxWithAnAzureCredentialPutsLegatosAzWrapperOverEveryRealAz(t *testing.T) {
	cellar, bin := t.TempDir(), t.TempDir()
	realAz := filepath.Join(cellar, "az")
	_ = os.WriteFile(realAz, []byte("#!/bin/sh\n"), 0o755)
	_ = os.Symlink(realAz, filepath.Join(bin, "az"))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("AZURE_CONFIG_DIR", "/var/home/me/.azure")

	backend := &fakeBackend{}
	svc, s, _ := sandboxedService(t, backend, func(settings *SandboxSettings) {
		settings.Base.BinaryPath = "/opt/legato/legato"
		settings.Base.Azure = testAzure
	})
	createTask(t, s, "task-1")
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0); err != nil {
		t.Fatal(err)
	}
	plan := backend.plans[0]
	realMount := plan.Setenv["LEGATO_AZ_REAL"]
	if realMount == "" {
		t.Fatal("LEGATO_AZ_REAL is not set")
	}
	var wrapper string
	var kept bool
	for _, m := range plan.Mounts {
		if m.Dest == realAz {
			wrapper = m.Path
		}
		kept = kept || (m.Dest == realMount && m.Path == realAz)
	}
	if wrapper == "" || !kept {
		t.Fatalf("wrapper=%q kept=%v mounts=%+v", wrapper, kept, plan.Mounts)
	}
	script, err := os.ReadFile(wrapper)
	if err != nil || !strings.Contains(string(script), "'/opt/legato/legato' credential exec 'azure-reader'") || !strings.Contains(string(script), testAzure.TenantID) {
		t.Fatalf("the wrapper over az: %v\n%s", err, script)
	}
	// az keeps its configuration in the sandbox's own home, not a folder of
	// the person's the session inherited the name of.
	if !slices.Contains(plan.Unsetenv, "AZURE_CONFIG_DIR") {
		t.Errorf("AZURE_CONFIG_DIR is kept: %v", plan.Unsetenv)
	}
}

// Without an azure credential, or outside the sandbox, az is untouched.
func TestWithoutAnAzureCredentialOrASandboxAzIsTheRealOne(t *testing.T) {
	bin := t.TempDir()
	_ = os.WriteFile(filepath.Join(bin, "az"), []byte("#!/bin/sh\n"), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	backend := &fakeBackend{}
	svc, s, mt := sandboxedService(t, backend)
	createTask(t, s, "task-1")
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0); err != nil {
		t.Fatal(err)
	}
	if real := backend.plans[0].Setenv["LEGATO_AZ_REAL"]; real != "" {
		t.Fatalf("no azure credential: LEGATO_AZ_REAL = %q", real)
	}

	backend = &fakeBackend{}
	svc, s, mt = sandboxedService(t, backend, func(settings *SandboxSettings) { settings.Base.Azure = testAzure })
	createTask(t, s, "task-2")
	if err := svc.SpawnAgent(context.Background(), "task-2", 0, 0, AgentSpawnOptions{Unsandboxed: true}); err != nil {
		t.Fatal(err)
	}
	if len(backend.plans) != 0 {
		t.Fatalf("an unsandboxed agent got a plan: %+v", backend.plans)
	}
	if env := mt.envVarsFor("legato-task-2"); env["LEGATO_AZ_REAL"] != "" || strings.Contains(env["PATH"], "az") {
		t.Fatalf("outside the sandbox: %v", env)
	}
}

// Outside the sandbox the session is still signed out of the person's gh
// login, so its gh goes to Legato's wrapper by default.
func TestAnAgentOutsideTheSandboxIsSignedOutOfThePersonsGHLogin(t *testing.T) {
	backend := &fakeBackend{}
	svc, s, mt := sandboxedService(t, backend)
	isolation := fixedSessionEnv{"GH_TOKEN": GHSignedOut, "GH_CONFIG_DIR": filepath.Join(t.TempDir(), "gh-config")}
	svc.(interface{ SetSessionEnv(SessionEnvProvider) }).SetSessionEnv(isolation)
	createTask(t, s, "task-1")
	createTask(t, s, "task-2")
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0, AgentSpawnOptions{Unsandboxed: true}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SpawnAgent(context.Background(), "task-2", 0, 0); err != nil {
		t.Fatal(err)
	}
	outside := mt.envVarsFor("legato-task-1")
	if outside["GH_TOKEN"] != GHSignedOut || outside["GH_CONFIG_DIR"] != isolation["GH_CONFIG_DIR"] {
		t.Errorf("outside the sandbox: GH_TOKEN = %q, GH_CONFIG_DIR = %q", outside["GH_TOKEN"], outside["GH_CONFIG_DIR"])
	}
	inside := mt.envVarsFor("legato-task-2")
	if inside["GH_TOKEN"] != GHSignedOut || inside["GH_CONFIG_DIR"] == "" {
		t.Errorf("inside the sandbox: %v", inside)
	}
}

// A sandboxed agent works in the job clone made for its task, which is in
// Legato's data folder, also when it is started again in it; another
// task's agent cannot be given it.
func TestASandboxedAgentWorksInItsTasksJobCloneAndNoOther(t *testing.T) {
	data := t.TempDir()
	backend := &fakeBackend{}
	svc, s, _ := sandboxedService(t, backend, func(settings *SandboxSettings) { settings.Base.DataDir = data })
	createTask(t, s, "task-1")
	createTask(t, s, "task-2")
	clone := filepath.Join(data, "jobs", "ex-old", "widget")
	if err := os.MkdirAll(clone, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := s.CreateJobClone(ctx, store.JobClone{ExecutionID: "ex-old", TaskID: "task-1", Repo: "acme/widget", Path: clone, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}

	if err := svc.SpawnAgent(ctx, "task-1", 0, 0, AgentSpawnOptions{WorkingDir: clone}); err != nil {
		t.Fatalf("the task's own job clone: %v", err)
	}
	if got := backend.plans[len(backend.plans)-1].Chdir; got != clone {
		t.Fatalf("the agent works in %s, want %s", got, clone)
	}
	if err := svc.SpawnAgent(ctx, "task-2", 0, 0, AgentSpawnOptions{WorkingDir: clone}); err == nil {
		t.Fatal("another task's agent was given the job clone")
	}
}

// A task that joined a job clone, for the next branch of a stack, works in
// it in the sandbox too.
func TestASandboxedAgentWorksInAJobCloneItsTaskJoined(t *testing.T) {
	data := t.TempDir()
	backend := &fakeBackend{}
	svc, s, _ := sandboxedService(t, backend, func(settings *SandboxSettings) { settings.Base.DataDir = data })
	createTask(t, s, "task-1")
	createTask(t, s, "task-2")
	clone := filepath.Join(data, "jobs", "ex-old", "widget")
	if err := os.MkdirAll(clone, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	id, err := s.CreateJobClone(ctx, store.JobClone{ExecutionID: "ex-old", TaskID: "task-1", Repo: "acme/widget", Path: clone, CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AttachJobCloneTask(ctx, id, "task-2", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := svc.SpawnAgent(ctx, "task-2", 0, 0, AgentSpawnOptions{WorkingDir: clone}); err != nil {
		t.Fatalf("a job clone the task joined: %v", err)
	}
}

// A workflow agent about a task works in that task's job clone: the
// learning workflow's curator starts there once the task's agent submits its
// reflection (LEG-156). A workflow agent about another task is refused it.
func TestAWorkflowAgentWorksInTheJobCloneOfTheTaskItConcerns(t *testing.T) {
	data := t.TempDir()
	backend := &fakeBackend{}
	svc, s, _ := sandboxedService(t, backend, func(settings *SandboxSettings) { settings.Base.DataDir = data })
	for _, id := range []string{"task-1", "task-2", "wf-1", "wf-2"} {
		createTask(t, s, id)
	}
	clone := filepath.Join(data, "jobs", "ex-old", "widget")
	if err := os.MkdirAll(clone, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := s.CreateJobClone(ctx, store.JobClone{ExecutionID: "ex-old", TaskID: "task-1", Repo: "acme/widget", Path: clone, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}

	curator := AgentSpawnOptions{WorkingDir: clone, ExecutionKind: store.ExecutionWorkflowAgent, AttributionTaskID: "task-1", WorkflowRunID: "wr-1"}
	if err := svc.SpawnAgent(ctx, "wf-1", 0, 0, curator); err != nil {
		t.Fatalf("a workflow agent about the clone's task: %v", err)
	}
	if got := backend.plans[len(backend.plans)-1].Chdir; got != clone {
		t.Fatalf("the agent works in %s, want %s", got, clone)
	}
	other := AgentSpawnOptions{WorkingDir: clone, ExecutionKind: store.ExecutionWorkflowAgent, AttributionTaskID: "task-2", WorkflowRunID: "wr-2"}
	if err := svc.SpawnAgent(ctx, "wf-2", 0, 0, other); err == nil {
		t.Fatal("a workflow agent about another task was given the job clone")
	}
}

// linkedHome is a folder whose "home" is a link to "var/home", as on a host
// whose /home is var/home (Fedora Atomic), with "me" in it. It returns home
// as reached through the link and as it really is.
func linkedHome(t *testing.T) (linked, real string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real = filepath.Join(root, "var", "home", "me")
	if err := os.MkdirAll(real, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("var", "home"), filepath.Join(root, "home")); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(root, "home", "me"), real
}

// A job clone is the task's however its path is spelled: Legato's data
// folder and the clone's record may name it through the link while the
// agent's working folder, read back from its pane, is where it really is,
// or the other way round. Another task's agent is still refused it.
func TestASandboxedAgentFindsItsJobCloneThroughALinkedHome(t *testing.T) {
	for _, tc := range []struct {
		name               string
		dataLinked, linked bool // data folder and clone record; working folder
	}{
		{"recorded through the link, resumed where it really is", true, false},
		{"recorded where it really is, resumed through the link", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			linked, real := linkedHome(t)
			homeFor := func(throughLink bool) string {
				if throughLink {
					return linked
				}
				return real
			}
			data := filepath.Join(homeFor(tc.dataLinked), ".local", "share", "legato")
			clone := filepath.Join(data, "jobs", "ex-old", "widget")
			if err := os.MkdirAll(clone, 0o700); err != nil {
				t.Fatal(err)
			}
			workDir := filepath.Join(homeFor(tc.linked), ".local", "share", "legato", "jobs", "ex-old", "widget")

			backend := &fakeBackend{}
			svc, s, _ := sandboxedService(t, backend, func(settings *SandboxSettings) { settings.Base.DataDir = data })
			createTask(t, s, "task-1")
			createTask(t, s, "task-2")
			ctx := context.Background()
			if _, err := s.CreateJobClone(ctx, store.JobClone{ExecutionID: "ex-old", TaskID: "task-1", Repo: "acme/widget", Path: clone, CreatedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}

			if err := svc.SpawnAgent(ctx, "task-1", 0, 0, AgentSpawnOptions{WorkingDir: workDir}); err != nil {
				t.Fatalf("the task's own job clone: %v", err)
			}
			want := filepath.Join(real, ".local", "share", "legato", "jobs", "ex-old", "widget")
			if got := backend.plans[len(backend.plans)-1].Chdir; got != want {
				t.Fatalf("the agent works in %s, want %s", got, want)
			}
			if err := svc.SpawnAgent(ctx, "task-2", 0, 0, AgentSpawnOptions{WorkingDir: workDir}); err == nil {
				t.Fatal("another task's agent was given the job clone")
			}
		})
	}
}

// promptsOffAdapter is fakeAdapter whose tool can turn its prompts off.
type promptsOffAdapter struct{ *fakeAdapter }

func (promptsOffAdapter) PromptsOffArgs() []string { return []string{"--no-prompts", "a b"} }

func TestAnUnattendedAgentRunsInTheSandboxWithItsPromptsOff(t *testing.T) {
	backend := &fakeBackend{}
	svc, s, mt := sandboxedService(t, backend)
	createTask(t, s, "task-1")
	// A tool that cannot turn its prompts off is refused before anything starts.
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0, AgentSpawnOptions{Unattended: true}); err == nil || !strings.Contains(err.Error(), "permission prompts") {
		t.Fatalf("err %v", err)
	}
	if lines := mt.sentLinesFor("legato-task-1"); len(lines) != 0 {
		t.Fatalf("launched %v", lines)
	}

	svc = NewAgentService(s, mt, t.TempDir(), AgentServiceOptions{
		Adapter: promptsOffAdapter{&fakeAdapter{name: "claude-code", launchFn: func(map[string]string, string, string, string) string { return "fake-tool" }}},
		Sandbox: &SandboxSettings{Backend: backend, Base: SandboxPlanInput{Home: t.TempDir(), DefaultMounts: true}},
	})
	svc.(interface{ SetBrokerEnv(SessionEnvProvider) }).SetBrokerEnv(testBrokerEnv(t))
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0, AgentSpawnOptions{Unattended: true, Unsandboxed: true}); err != nil {
		t.Fatal(err)
	}
	if lines := mt.sentLinesFor("legato-task-1"); len(lines) == 0 || !strings.HasPrefix(lines[0], "env -u CLAUDE_CONFIG_DIR SANDBOX") || !strings.HasSuffix(lines[0], " -- fake-tool --no-prompts 'a b'") {
		t.Fatalf("launch = %v", lines)
	}
}

func TestAnUnattendedAgentIsRefusedWithoutTheSandbox(t *testing.T) {
	t.Parallel()
	s, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	mt := newMockTmux()
	svc := NewAgentService(s, mt, t.TempDir(), AgentServiceOptions{
		Adapter: promptsOffAdapter{&fakeAdapter{name: "claude-code", launchFn: func(map[string]string, string, string, string) string { return "fake-tool" }}},
	})
	createTask(t, s, "task-1")
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0, AgentSpawnOptions{Unattended: true}); err == nil || !strings.Contains(err.Error(), "sandbox") {
		t.Fatalf("err %v", err)
	}
	if lines := mt.sentLinesFor("legato-task-1"); len(lines) != 0 {
		t.Fatalf("launched %v", lines)
	}
}

func TestAThrowawayCheckoutFallsBackToReadOnlyWithoutOverlays(t *testing.T) {
	for _, overlay := range []bool{true, false} {
		backend := &fakeBackend{overlay: overlay}
		svc, s, _ := sandboxedService(t, backend)
		createTask(t, s, "task-1")
		dir := t.TempDir()
		if got := svc.(CheckoutOverlayProber).CheckoutOverlayAvailable(); got != overlay {
			t.Fatalf("overlay available = %v, want %v", got, overlay)
		}
		if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0, AgentSpawnOptions{WorkingDir: dir, ReadOnlyCheckout: true, ThrowawayCheckout: true}); err != nil {
			t.Fatal(err)
		}
		want := sandbox.ReadOnly
		if overlay {
			want = sandbox.Overlay
		}
		var kind sandbox.Kind = -1
		for _, m := range backend.plans[0].Mounts {
			if m.Path == dir {
				kind = m.Kind
			}
		}
		if kind != want {
			t.Fatalf("overlay %v: the checkout's mount kind = %v, want %v", overlay, kind, want)
		}
	}
}

// The person may paste an image long after the agent started. Its folder is
// made at the start, so it is in the sandbox from the first moment, read
// only and the task's own: a folder made later would never show inside.
func TestASandboxedAgentSeesItsTasksPastedImagesFolderFromTheStart(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	backend := &fakeBackend{}
	svc, s, _ := sandboxedService(t, backend)
	createTask(t, s, "task-1")
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0); err != nil {
		t.Fatal(err)
	}
	dir := PastedImageDir("task-1")
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		t.Fatalf("pasted images folder: %v", err)
	}
	// A pasted image may be private: the folders on the way are the user's only.
	for _, d := range []string{dir, filepath.Dir(dir), filepath.Dir(filepath.Dir(dir))} {
		info, err := os.Stat(d)
		if err != nil {
			t.Errorf("%s: %v", d, err)
		} else if info.Mode().Perm() != 0o700 {
			t.Errorf("%s: mode=%v", d, info.Mode().Perm())
		}
	}
	if m, ok := mountOf(backend.plans[0], dir); !ok || m.Kind != sandbox.ReadOnly {
		t.Fatalf("mount of %s = %+v, %v", dir, m, ok)
	}
	for _, m := range backend.plans[0].Mounts {
		if m.Path == filepath.Dir(dir) || m.Path == filepath.Dir(filepath.Dir(dir)) {
			t.Errorf("every task's pasted images are mounted: %+v", m)
		}
	}
}

// The task's agent, working in its job clone, completes the reflection step
// of the learning workflow, and the curator that the completion starts in
// the task's working folder runs in its sandbox there (LEG-156).
func TestCompletingAWorkflowStepFromAJobCloneStartsTheNextAgentThere(t *testing.T) {
	data := t.TempDir()
	backend := &fakeBackend{}
	agents, s, _ := sandboxedService(t, backend, func(settings *SandboxSettings) { settings.Base.DataDir = data })
	createTask(t, s, "task-1")
	clone := filepath.Join(data, "jobs", "ex-old", "widget")
	if err := os.MkdirAll(clone, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := s.CreateJobClone(ctx, store.JobClone{ExecutionID: "ex-old", TaskID: "task-1", Repo: "acme/widget", Path: clone, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	definition, err := workflowengine.Parse("learning.yaml", []byte(`
schema_version: 1
name: learning
title: Learning
inputs:
  task: {type: task, required: true}
  working_dir: {type: string, default: ""}
steps:
  - id: interview
    title: Request task reflection
    type: agent.interview
    with: {task: "${{ workflow.inputs.task }}"}
  - id: curator
    title: Curate task learning
    type: agent.run
    with: {prompt: curate, working_dir: "${{ workflow.inputs.working_dir }}"}
`))
	if err != nil {
		t.Fatal(err)
	}
	interview := &fakeWorkflowExecutor{typeName: "agent.interview", result: WorkflowExecutionResult{Status: "waiting_agent"}}
	workflows := NewWorkflowService(s, []WorkflowExecutor{interview, NewAgentRunExecutor(NewWorkflowAgentRunner(agents, s))})
	view, err := workflows.Start(ctx, definition, map[string]string{"task": "task-1", "working_dir": clone})
	if err != nil {
		t.Fatal(err)
	}
	view, err = workflows.Complete(ctx, view.Run.ID, "interview", view.Attempts[0].ID, nil, nil)
	if err != nil {
		t.Fatalf("completing the reflection step: %v", err)
	}
	if view.Run.CurrentStepID != "curator" || view.Run.Status != "running" {
		t.Fatalf("run %+v, want the curator running", view.Run)
	}
	if got := backend.plans[len(backend.plans)-1].Chdir; got != clone {
		t.Fatalf("the curator works in %s, want %s", got, clone)
	}
}

// A credential's variables reach the sandboxed tool even when their names
// are on the list of the operator's secrets the sandbox drops, whatever the
// profile (jira's JIRA_API_TOKEN, or an operator's own profile's NPM_TOKEN).
// A variable Legato hides by setting it empty is still dropped.
func TestASandboxKeepsTheCredentialVariablesLegatoSetsForTheSession(t *testing.T) {
	backend := &fakeBackend{}
	svc, s, _ := sandboxedService(t, backend)
	svc.(interface{ SetSessionEnv(SessionEnvProvider) }).SetSessionEnv(fixedSessionEnv{
		"JIRA_API_TOKEN": "lgk_jira", "JIRA_EMAIL": "bot@example.com", "JIRA_BASE_URL": "http://127.0.0.1:7788/c/jira",
		"NPM_TOKEN": "lgk_npm", "GITHUB_TOKEN": "",
	})
	createTask(t, s, "task-1")
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0); err != nil {
		t.Fatal(err)
	}
	plan := backend.plans[0]
	unset := plan.Unsetenv
	for name, value := range map[string]string{"JIRA_API_TOKEN": "lgk_jira", "NPM_TOKEN": "lgk_npm"} {
		if slices.Contains(unset, name) || plan.Setenv[name] != value {
			t.Errorf("%s = %q, unset %v", name, plan.Setenv[name], unset)
		}
	}
	for _, dropped := range []string{"GITHUB_TOKEN", "LEGATO_JIRA_TOKEN", "OP_SERVICE_ACCOUNT_TOKEN"} {
		if !slices.Contains(unset, dropped) {
			t.Errorf("%s is no longer unset: %v", dropped, unset)
		}
	}
}

// Without a runtime folder the sandbox's options are typed on its command
// line, where any host user can read them: a placeholder is not put there,
// and the name stays unset as before.
func TestASandboxWithoutARuntimeFolderPutsNoPlaceholderOnItsCommandLine(t *testing.T) {
	backend := &fakeBackend{}
	svc, s, _ := sandboxedService(t, backend, func(settings *SandboxSettings) { settings.Base.RuntimeDir = "" })
	svc.(interface{ SetSessionEnv(SessionEnvProvider) }).SetSessionEnv(fixedSessionEnv{"JIRA_API_TOKEN": "lgk_jira"})
	createTask(t, s, "task-1")
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0); err != nil {
		t.Fatal(err)
	}
	plan := backend.plans[0]
	if _, set := plan.Setenv["JIRA_API_TOKEN"]; set || !slices.Contains(plan.Unsetenv, "JIRA_API_TOKEN") {
		t.Fatalf("setenv %v unset %v", plan.Setenv, plan.Unsetenv)
	}
}
