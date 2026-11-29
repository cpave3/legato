package service

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/credential"
	"github.com/cpave3/legato/internal/engine/sandbox"
	"github.com/cpave3/legato/internal/engine/store"
)

// sshChanneledService is a sandboxed service whose sessions are given an SSH
// agent socket under the runtime folder, as the credential channels give
// one, and which waits at most wait for it.
func sshChanneledService(t *testing.T, wait time.Duration) (AgentService, *store.Store, *mockTmux, string) {
	t.Helper()
	var sock string
	svc, s, mt := sandboxedService(t, &fakeBackend{}, func(settings *SandboxSettings) {
		// A short folder: a Unix socket's path is limited to 108 bytes.
		dir, err := os.MkdirTemp("", "lg")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(dir) })
		settings.Base.RuntimeDir = dir
		settings.SocketWait = wait
		sock = filepath.Join(dir, "ssh", "ex", SSHSocketName)
	})
	svc.(interface{ SetSessionEnv(SessionEnvProvider) }).SetSessionEnv(fixedEnv{"SSH_AUTH_SOCK": sock})
	return svc, s, mt, sock
}

func listenAt(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Error(err)
		return
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Error(err)
		return
	}
	t.Cleanup(func() { ln.Close() })
}

// LEG-709: the channel host may open an execution's SSH socket a moment
// after the spawn (another process serves the channels); bwrap refuses to
// bind a path that is not there, so the launch waits for it.
func TestASandboxedLaunchWaitsForItsSSHSocket(t *testing.T) {
	svc, s, mt, sock := sshChanneledService(t, 5*time.Second)
	createTask(t, s, "task-1")
	var missingAtLaunch []string
	mt.onRunInPane = func(string) {
		if _, err := os.Lstat(sock); err != nil {
			missingAtLaunch = append(missingAtLaunch, sock)
		}
	}
	go func() {
		time.Sleep(150 * time.Millisecond)
		listenAt(t, sock)
	}()
	if err := svc.SpawnAgent(context.Background(), "task-1", 0, 0); err != nil {
		t.Fatal(err)
	}
	if len(mt.paneLaunchesFor("legato-task-1")) == 0 {
		t.Fatal("the agent was not launched")
	}
	if len(missingAtLaunch) > 0 {
		t.Fatalf("launched before %v existed", missingAtLaunch)
	}
}

func TestASandboxedLaunchFailsNamingASocketThatNeverAppears(t *testing.T) {
	svc, s, mt, sock := sshChanneledService(t, 200*time.Millisecond)
	createTask(t, s, "task-1")
	err := svc.SpawnAgent(context.Background(), "task-1", 0, 0)
	if err == nil || !strings.Contains(err.Error(), sock) {
		t.Fatalf("err = %v, want one naming %s", err, sock)
	}
	if launches := mt.paneLaunchesFor("legato-task-1"); len(launches) != 0 {
		t.Fatalf("launched anyway: %v", launches)
	}
	executions, _ := s.ListRunningExecutions(context.Background())
	if len(executions) != 0 {
		t.Fatalf("executions still running: %+v", executions)
	}
}

// With real bwrap: a socket the channel host opens after the launch began
// stops bwrap, and waiting for it lets the agent start with it bound.
func TestBwrapStartsWithAnSSHSocketOpenedLateOnceItIsWaitedFor(t *testing.T) {
	in := bwrapFixture(t)
	// A short folder: the fixture's may pass a Unix socket's 108 bytes.
	dir, err := os.MkdirTemp("", "lg")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	in.SSHSocket = filepath.Join(dir, "ssh", "ex-1", SSHSocketName)
	if out, err := runInSandbox(t, in, "true"); err == nil || !strings.Contains(out, "Can't find source path "+filepath.Dir(in.SSHSocket)) {
		t.Fatalf("bwrap started without the socket: %v %s", err, out)
	}
	go func() {
		time.Sleep(100 * time.Millisecond)
		listenAt(t, in.SSHSocket)
	}()
	settings := &SandboxSettings{SocketWait: 5 * time.Second}
	if err := settings.awaitSandboxSockets(context.Background(), sandboxSockets(in)); err != nil {
		t.Fatal(err)
	}
	if out, err := runInSandbox(t, in, "test -S "+in.SSHSocket); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

// A spawn cancelled while it waits (an HTTP caller gone) still records what
// it left: the session dead and the execution failed, not running.
func TestASpawnCancelledWhileWaitingForItsSocketRecordsTheFailure(t *testing.T) {
	svc, s, mt, _ := sshChanneledService(t, 5*time.Second)
	createTask(t, s, "task-1")
	ctx, cancel := context.WithCancel(context.Background())
	mt.onSpawn = func(string) { time.AfterFunc(100*time.Millisecond, cancel) }
	if err := svc.SpawnAgent(ctx, "task-1", 0, 0); err == nil {
		t.Fatal("the spawn succeeded without its socket")
	}
	bg := context.Background()
	if running, _ := s.ListRunningExecutions(bg); len(running) != 0 {
		t.Fatalf("executions still running: %+v", running)
	}
	// The session is dead, so no live one is found.
	if session, err := s.GetAgentSessionByTaskID(bg, "task-1"); err == nil && session.Status != "dead" {
		t.Fatalf("session still live: %+v", session)
	}
}

// LEG-720: a sandboxed agent that lives through a Legato restart keeps the
// SSH agent path it was given. The old Legato's listener goes with it and
// the new one makes the socket again at the same path; the sandbox must see
// the new socket, not the dead one it bound at its start.
func TestASandboxedAgentKeepsItsSSHAgentThroughARestart(t *testing.T) {
	in := bwrapFixture(t)
	if _, err := exec.LookPath("ssh-add"); err != nil {
		t.Skip("ssh-add is not installed")
	}
	keyPEM, _ := sshKeyPEM(t)
	t.Setenv("BROKER_SSH_KEY", keyPEM)
	// A short folder: the fixture's may pass a Unix socket's 108 bytes.
	dir, err := os.MkdirTemp("", "lg")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	channelsOf := func() *CredentialChannels {
		f := newBrokerFixture(t, sshCredential())
		return NewCredentialChannels(f.broker, CredentialChannelsOptions{SSHSocketDir: filepath.Join(dir, "ssh")})
	}
	execution := credential.Execution{TaskID: "task-1", ExecutionID: "ex-1"}
	before := channelsOf()
	closer, err := before.SSHServer().Listen(before.SSHSocketPath("ex-1"), execution)
	if err != nil {
		t.Fatal(err)
	}
	in.SSHSocket = before.SSHSocketPath("ex-1")
	ready, restarted := filepath.Join(in.WorkDir, "ready"), filepath.Join(in.WorkDir, "restarted")
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	args, err := sandbox.Bwrap{}.Wrap(plan, []string{"sh", "-c", `ssh-add -l && touch ` + ready + `
while [ ! -e ` + restarted + ` ]; do sleep 0.05; done
ssh-add -l`})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = append(os.Environ(), "HOME="+in.Home, "SSH_AUTH_SOCK="+in.SSHSocket)
	var out strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("the sandbox ended before the restart: %v: %s", err, out.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("the sandbox never listed its keys: %s", out.String())
		}
		time.Sleep(20 * time.Millisecond)
	}

	// The restart: the old listener closes, a new process serves the path.
	_ = closer.Close()
	after := channelsOf()
	if after.SSHSocketPath("ex-1") != in.SSHSocket {
		t.Fatalf("the path moved: %s, was %s", after.SSHSocketPath("ex-1"), in.SSHSocket)
	}
	closer, err = after.SSHServer().Listen(after.SSHSocketPath("ex-1"), execution)
	if err != nil {
		t.Fatal(err)
	}
	defer closer.Close()
	if err := os.WriteFile(restarted, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("after the restart: %v: %s", err, out.String())
		}
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("the sandbox did not finish: %s", out.String())
	}
	if got := strings.Count(out.String(), "homelab"); got != 2 {
		t.Fatalf("listed the key %d times, want before and after the restart:\n%s", got, out.String())
	}
}
