package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// hostNetworkFixture is an agent service with Legato's sandbox and its
// filtered Docker socket on, as a restartFixture.
func hostNetworkFixture(t *testing.T) (restartFixture, *SandboxDocker) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	svc, s, mt, docker := dockerSandboxedService(t, &fakeBackend{}, &fakeDockerCleaner{})
	svc.(*agentService).nativeBindTimeout = time.Millisecond
	return restartFixture{svc: svc, store: s, tmux: mt, bus: &recordingPublisher{}}, docker
}

func (f restartFixture) execution(t *testing.T, taskID string) *store.AgentSession {
	t.Helper()
	session, err := f.store.GetAgentSessionByTaskID(context.Background(), taskID)
	if err != nil {
		t.Fatal(err)
	}
	return session
}

func TestAnAgentMayBeStartedWithTheHostNetworkForItsContainers(t *testing.T) {
	f, docker := hostNetworkFixture(t)
	ctx := context.Background()
	createTask(t, f.store, "on")
	createTask(t, f.store, "off")
	if err := f.svc.SpawnAgent(ctx, "on", 0, 0, AgentSpawnOptions{WorkingDir: t.TempDir(), DockerHostNetwork: true}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.SpawnAgent(ctx, "off", 0, 0, AgentSpawnOptions{WorkingDir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	for task, want := range map[string]bool{"on": true, "off": false} {
		session := f.execution(t, task)
		if session.DockerHostNetwork != want || docker.HostNetwork(session.ExecutionID) != want {
			t.Errorf("%s: saved %v, proxy told %v; want %v", task, session.DockerHostNetwork, docker.HostNetwork(session.ExecutionID), want)
		}
	}
	agents, err := f.svc.ListAgents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range agents {
		if a.DockerHostNetwork != (a.TaskID == "on") {
			t.Errorf("%s listed with DockerHostNetwork %v", a.TaskID, a.DockerHostNetwork)
		}
	}
}

// Asking for it where it cannot apply is refused, not ignored: the caller
// would otherwise believe the agent has it.
func TestTheHostNetworkIsRefusedWhereItCannotApply(t *testing.T) {
	f, _ := hostNetworkFixture(t)
	ctx := context.Background()
	reeve, err := f.store.CreateReeveTask(ctx, "The Reeve")
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		task string
		opt  AgentSpawnOptions
	}{
		"outside the sandbox": {"t-1", AgentSpawnOptions{Unsandboxed: true}},
		"the Reeve":           {reeve, AgentSpawnOptions{}},
		"a swarm worker":      {"t-2", AgentSpawnOptions{ParentTaskID: "t-parent", SubtaskID: "st-1", Role: "worker"}},
		"a workflow's agent":  {"t-3", AgentSpawnOptions{WorkflowRunID: "run-1"}},
		"an unattended agent": {"t-4", AgentSpawnOptions{Unattended: true}},
		"a read-only agent":   {"t-5", AgentSpawnOptions{ReadOnlyCheckout: true}},
	} {
		if tc.task != reeve {
			createTask(t, f.store, tc.task)
		}
		tc.opt.DockerHostNetwork = true
		tc.opt.WorkingDir = t.TempDir()
		err := f.svc.SpawnAgent(ctx, tc.task, 0, 0, tc.opt)
		if !errors.Is(err, ErrDockerHostNetwork) {
			t.Errorf("%s: err = %v, want ErrDockerHostNetwork", name, err)
		}
		if f.tmux.sessionAlive("legato-" + tc.task) {
			t.Errorf("%s: an agent was started", name)
		}
	}
	// With the sandbox but no Docker in it there is nothing to allow.
	svc, s, mt := sandboxedService(t, &fakeBackend{})
	createTask(t, s, "t-6")
	if err := svc.SpawnAgent(ctx, "t-6", 0, 0, AgentSpawnOptions{WorkingDir: t.TempDir(), DockerHostNetwork: true}); !errors.Is(err, ErrDockerHostNetwork) || mt.sessionAlive("legato-t-6") {
		t.Fatalf("without Docker in the sandbox: %v", err)
	}
}

func TestAReloadKeepsTheHostNetworkOrChangesIt(t *testing.T) {
	f, docker := hostNetworkFixture(t)
	ctx := context.Background()
	createTask(t, f.store, "task-r")
	cwd := t.TempDir()
	if err := f.svc.SpawnAgent(ctx, "task-r", 0, 0, AgentSpawnOptions{AgentKind: "claude-code", WorkingDir: cwd, DockerHostNetwork: true}); err != nil {
		t.Fatal(err)
	}
	f.reportConversation(t, "task-r", cwd)

	// A plain reload keeps it.
	if err := f.svc.(AgentRestarter).RestartAgent(ctx, "task-r", nil); err != nil {
		t.Fatal(err)
	}
	if s := f.execution(t, "task-r"); !s.DockerHostNetwork || !docker.HostNetwork(s.ExecutionID) {
		t.Fatalf("after a reload: saved %v, proxy %v", s.DockerHostNetwork, docker.HostNetwork(s.ExecutionID))
	}

	// Turning it off starts a new execution without it, and says so.
	f.reportConversation(t, "task-r", cwd)
	before := f.execution(t, "task-r").ExecutionID
	f.clearSent()
	if err := f.svc.(DockerHostNetworkSwitcher).RestartAgentSettingDockerHostNetwork(ctx, "task-r", nil, false); err != nil {
		t.Fatal(err)
	}
	s := f.execution(t, "task-r")
	if s.ExecutionID == before || s.DockerHostNetwork || docker.HostNetwork(s.ExecutionID) {
		t.Fatalf("after turning it off: execution %s (was %s), saved %v", s.ExecutionID, before, s.DockerHostNetwork)
	}
	if note := sentLineEventually(t, f.tmux, "task-r", "[legato sandbox] "); !strings.Contains(note, "host network") {
		t.Fatalf("note = %q, want it to say the host network was taken away", note)
	}

	// And on again.
	f.reportConversation(t, "task-r", cwd)
	if err := f.svc.(DockerHostNetworkSwitcher).RestartAgentSettingDockerHostNetwork(ctx, "task-r", nil, true); err != nil {
		t.Fatal(err)
	}
	if s := f.execution(t, "task-r"); !s.DockerHostNetwork {
		t.Fatal("turning it on did not keep it")
	}

	// Leaving the sandbox leaves the filtered socket, and the option with it.
	f.reportConversation(t, "task-r", cwd)
	if _, err := f.svc.(SandboxSwitcher).RestartAgentSwitchingSandbox(ctx, "task-r", nil); err != nil {
		t.Fatal(err)
	}
	if s := f.execution(t, "task-r"); s.Sandboxed || s.DockerHostNetwork {
		t.Fatalf("outside the sandbox: sandboxed %v, host network %v", s.Sandboxed, s.DockerHostNetwork)
	}
	f.reportConversation(t, "task-r", cwd)
	if err := f.svc.(DockerHostNetworkSwitcher).RestartAgentSettingDockerHostNetwork(ctx, "task-r", nil, true); !errors.Is(err, ErrDockerHostNetwork) {
		t.Fatalf("turning it on outside the sandbox: %v", err)
	}
}

func TestResumingAnInterruptedAgentKeepsTheHostNetwork(t *testing.T) {
	f, _ := hostNetworkFixture(t)
	ctx := context.Background()
	cwd := t.TempDir()
	f.interruptedAgent(t, "task-i", cwd, true, AgentSpawnOptions{AgentKind: "claude-code", WorkingDir: cwd, DockerHostNetwork: true})
	if err := f.interrupted().ResumeInterruptedAgent(ctx, "task-i", false); err != nil {
		t.Fatal(err)
	}
	if s := f.execution(t, "task-i"); !s.DockerHostNetwork {
		t.Fatal("the resumed agent lost the host network")
	}
}

// repoHostNetworkFixture is hostNetworkFixture with
// agents.sandbox.docker.host_network_repos naming autopilot, and two
// checkouts: one of autopilot, one of another repository.
func repoHostNetworkFixture(t *testing.T) (f restartFixture, docker *SandboxDocker, autopilot, other string) {
	t.Helper()
	f, docker = hostNetworkFixture(t)
	docker.HostNetworkRepos = []string{"github.com/autopilot-dev/autopilot"}
	autopilot, other = t.TempDir(), t.TempDir()
	f.svc.(*agentService).checkoutInspector = CheckoutInspectFunc(func(dir string) (*store.CodeContext, error) {
		switch dir {
		case autopilot:
			return &store.CodeContext{Repo: "git@github.com:autopilot-dev/autopilot.git"}, nil
		case other:
			return &store.CodeContext{Repo: "git@github.com:acme/web.git"}, nil
		}
		return nil, nil
	})
	return f, docker, autopilot, other
}

func TestARepositorysAgentsGetTheHostNetworkByDefault(t *testing.T) {
	f, docker, autopilot, other := repoHostNetworkFixture(t)
	ctx := context.Background()
	for name, tc := range map[string]struct {
		dir  string
		opt  AgentSpawnOptions
		want bool
	}{
		"t-plain":     {autopilot, AgentSpawnOptions{}, true},
		"t-workflow":  {autopilot, AgentSpawnOptions{WorkflowRunID: "run-1"}, true},
		"t-other":     {other, AgentSpawnOptions{}, false},
		"t-other-wf":  {other, AgentSpawnOptions{WorkflowRunID: "run-3"}, false},
		"t-read-only": {autopilot, AgentSpawnOptions{ReadOnlyCheckout: true}, false},
		"t-swarm":     {autopilot, AgentSpawnOptions{ParentTaskID: "t-parent", SubtaskID: "st-1", Role: "worker"}, false},
	} {
		createTask(t, f.store, name)
		tc.opt.WorkingDir = tc.dir
		if err := f.svc.SpawnAgent(ctx, name, 0, 0, tc.opt); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		session := f.execution(t, name)
		if session.DockerHostNetwork != tc.want || docker.HostNetwork(session.ExecutionID) != tc.want {
			t.Errorf("%s: saved %v, proxy told %v; want %v", name, session.DockerHostNetwork, docker.HostNetwork(session.ExecutionID), tc.want)
		}
	}
}

// The setting is a default, never a request: where it cannot apply the
// agent starts without it, rather than being refused.
func TestTheReeveNeverGetsARepositorysHostNetwork(t *testing.T) {
	f, docker, autopilot, _ := repoHostNetworkFixture(t)
	ctx := context.Background()
	reeve, err := f.store.CreateReeveTask(ctx, "The Reeve")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.SpawnAgent(ctx, reeve, 0, 0, AgentSpawnOptions{WorkingDir: autopilot}); err != nil {
		t.Fatal(err)
	}
	if s := f.execution(t, reeve); s.DockerHostNetwork || docker.HostNetwork(s.ExecutionID) {
		t.Fatal("the Reeve got the host network")
	}
}

// Reload without host network takes it away for that execution, though the
// repository grants it.
func TestReloadingWithoutTheHostNetworkOverridesTheRepository(t *testing.T) {
	f, docker, autopilot, _ := repoHostNetworkFixture(t)
	ctx := context.Background()
	createTask(t, f.store, "task-r")
	if err := f.svc.SpawnAgent(ctx, "task-r", 0, 0, AgentSpawnOptions{AgentKind: "claude-code", WorkingDir: autopilot}); err != nil {
		t.Fatal(err)
	}
	if !f.execution(t, "task-r").DockerHostNetwork {
		t.Fatal("the repository's agent did not get the host network")
	}
	f.reportConversation(t, "task-r", autopilot)
	if err := f.svc.(DockerHostNetworkSwitcher).RestartAgentSettingDockerHostNetwork(ctx, "task-r", nil, false); err != nil {
		t.Fatal(err)
	}
	if s := f.execution(t, "task-r"); s.DockerHostNetwork || docker.HostNetwork(s.ExecutionID) {
		t.Fatal("turning it off left it on")
	}
}

// A workflow agent has the host network only from its repository, which a
// request may not give it: a reload or a resume must not replay it as one.
func TestAWorkflowAgentKeepsItsRepositorysHostNetworkThroughAReloadAndAResume(t *testing.T) {
	f, docker, autopilot, _ := repoHostNetworkFixture(t)
	ctx := context.Background()
	opt := AgentSpawnOptions{AgentKind: "claude-code", WorkingDir: autopilot, WorkflowRunID: "run-1"}
	createTask(t, f.store, "task-w")
	if err := f.svc.SpawnAgent(ctx, "task-w", 0, 0, opt); err != nil {
		t.Fatal(err)
	}
	f.reportConversation(t, "task-w", autopilot)
	if err := f.svc.(AgentRestarter).RestartAgent(ctx, "task-w", nil); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if s := f.execution(t, "task-w"); !s.DockerHostNetwork || !docker.HostNetwork(s.ExecutionID) {
		t.Fatal("the reloaded workflow agent lost the host network")
	}

	f.interruptedAgent(t, "task-i", autopilot, true, AgentSpawnOptions{AgentKind: "claude-code", WorkingDir: autopilot, WorkflowRunID: "run-2"})
	if err := f.interrupted().ResumeInterruptedAgent(ctx, "task-i", false); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if s := f.execution(t, "task-i"); !s.DockerHostNetwork {
		t.Fatal("the resumed workflow agent lost the host network")
	}
}

// Kept from before, the host network is dropped where a request would be
// refused and the repository no longer grants it.
func TestAKeptHostNetworkIsDroppedOnceTheRepositoryNoLongerGrantsIt(t *testing.T) {
	f, docker, autopilot, _ := repoHostNetworkFixture(t)
	ctx := context.Background()
	createTask(t, f.store, "task-w")
	if err := f.svc.SpawnAgent(ctx, "task-w", 0, 0, AgentSpawnOptions{AgentKind: "claude-code", WorkingDir: autopilot, WorkflowRunID: "run-1"}); err != nil {
		t.Fatal(err)
	}
	f.reportConversation(t, "task-w", autopilot)
	docker.HostNetworkRepos = nil
	if err := f.svc.(AgentRestarter).RestartAgent(ctx, "task-w", nil); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if s := f.execution(t, "task-w"); s.DockerHostNetwork || docker.HostNetwork(s.ExecutionID) {
		t.Fatal("the workflow agent kept the host network its repository no longer grants")
	}
}
