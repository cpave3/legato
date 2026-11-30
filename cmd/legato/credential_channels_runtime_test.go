package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

func channelsTestBroker(t *testing.T, db *store.Store, credentials ...config.CredentialConfig) *service.CredentialBroker {
	t.Helper()
	broker, err := service.NewCredentialBroker(db, service.NewApprovalService(db, service.ApprovalServiceOptions{}), service.CredentialBrokerOptions{Credentials: credentials})
	if err != nil {
		t.Fatal(err)
	}
	return broker
}

func channelsTestDB(t *testing.T) *store.Store {
	t.Helper()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "legato.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func sshTestKey(t *testing.T) string {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(block))
}

func shortDir(t *testing.T) string {
	t.Helper()
	// Unix socket paths are short; t.TempDir() can be long.
	dir, err := os.MkdirTemp("/tmp", "lgch")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func TestOnlyOneProcessHostsTheChannels(t *testing.T) {
	dir := shortDir(t)
	db := channelsTestDB(t)
	t.Setenv("CH_TEST_KEY", "sk-test")
	creds := []config.CredentialConfig{{Name: "eleven", Secret: "env://CH_TEST_KEY", Profile: "elevenlabs"}}
	cfg := &config.Config{Credentials: creds, CredentialChannels: config.CredentialChannelsConfig{HTTPProxy: config.HTTPProxyChannelConfig{Listen: "127.0.0.1:0"}}}

	first := startChannelHost(context.Background(), cfg, db, channelsTestBroker(t, db, creds...), nil, dir)
	defer first.Stop()
	second := startChannelHost(context.Background(), cfg, db, channelsTestBroker(t, db, creds...), nil, dir)
	defer second.Stop()

	if !first.Owner() || second.Owner() {
		t.Fatalf("owners: first %v second %v", first.Owner(), second.Owner())
	}
	url := readProxyURL(dir)
	if url == "" || url != first.ProxyURL() {
		t.Fatalf("proxy url %q, first serves %q", url, first.ProxyURL())
	}
	// Any process gives its sessions the owner's address.
	env, err := second.Channels().SessionEnv(context.Background(), "t1", "ex-1")
	if err != nil || env["ELEVENLABS_BASE_URL"] != url+"/c/eleven" {
		t.Fatalf("env = %v, %v", env, err)
	}
	resp, err := http.Get(url + "/c/eleven/v1/voices")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("status %d; want 401 for a request with no key", resp.StatusCode)
	}

	first.Stop()
	if readProxyURL(dir) != "" {
		t.Fatal("the address file outlived its host")
	}
}

func TestTheHostOpensASocketForEachRunningExecution(t *testing.T) {
	dir := shortDir(t)
	db := channelsTestDB(t)
	t.Setenv("CH_SSH_KEY", sshTestKey(t))
	creds := []config.CredentialConfig{{Name: "homelab", Secret: "env://CH_SSH_KEY", Profile: "ssh", Type: "keypair"}}
	cfg := &config.Config{Credentials: creds}
	ctx := context.Background()
	if err := db.CreateExecution(ctx, store.Execution{ID: "ex-run", Kind: store.ExecutionInteractive, Status: store.ExecutionRunning, TaskID: "t1", ExecutionTaskID: "t1", StartedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}

	host := startChannelHost(ctx, cfg, db, channelsTestBroker(t, db, creds...), nil, dir)
	defer host.Stop()
	host.Reconcile(ctx)
	path := host.Channels().SSHSocketPath("ex-run")
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatalf("no socket for a running execution: %v", err)
	}
	keys, err := agent.NewClient(conn).List()
	conn.Close()
	if err != nil || len(keys) != 1 || keys[0].Comment != "homelab" {
		t.Fatalf("keys = %v, %v", keys, err)
	}

	_ = db.TerminalizeExecution(ctx, "ex-run", store.ExecutionSucceeded)
	host.Reconcile(ctx)
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("socket of an ended execution still there: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("folder of an ended execution still there: %v", err)
	}
}

func sshChannelsConfig(t *testing.T) (*config.Config, []config.CredentialConfig) {
	t.Helper()
	t.Setenv("CH_SSH_KEY", sshTestKey(t))
	creds := []config.CredentialConfig{{Name: "homelab", Secret: "env://CH_SSH_KEY", Profile: "ssh", Type: "keypair"}}
	return &config.Config{Credentials: creds}, creds
}

func listKeysAt(t *testing.T, path string) []*agent.Key {
	t.Helper()
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatalf("no agent at %s: %v", path, err)
	}
	defer conn.Close()
	keys, err := agent.NewClient(conn).List()
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

func runningExecution(t *testing.T, db *store.Store, id string, started time.Time, sandboxed bool) {
	t.Helper()
	ctx := context.Background()
	sessionID, err := db.InsertAgentSessionReturningID(ctx, store.AgentSession{TaskID: "t-" + id, TmuxSession: "legato-t-" + id, Status: "running", Sandboxed: sandboxed})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.CreateExecution(ctx, store.Execution{ID: id, Kind: store.ExecutionInteractive, Status: store.ExecutionRunning, TaskID: "t-" + id, ExecutionTaskID: "t-" + id, TaskTitle: "Task " + id, AgentSessionID: &sessionID, StartedAt: started.UTC()}); err != nil {
		t.Fatal(err)
	}
}

// LEG-720: an agent that lives through a restart keeps its SSH agent at the
// path it was given. The folder that holds the socket outlives the stop, as
// the sandbox binds the folder.
func TestARunningAgentKeepsItsSSHAgentThroughARestart(t *testing.T) {
	dir := shortDir(t)
	db := channelsTestDB(t)
	cfg, creds := sshChannelsConfig(t)
	ctx := context.Background()
	before := startChannelHost(ctx, cfg, db, channelsTestBroker(t, db, creds...), nil, dir)
	// As a spawn gives it, in this process or another.
	before.Channels().PrepareSession("ex-run")
	runningExecution(t, db, "ex-run", time.Now(), true)
	if _, err := before.Channels().SessionEnv(ctx, "t-ex-run", "ex-run"); err != nil {
		t.Fatal(err)
	}
	before.Reconcile(ctx)
	path := before.Channels().SSHSocketPath("ex-run")
	if keys := listKeysAt(t, path); len(keys) != 1 || keys[0].Comment != "homelab" {
		t.Fatalf("keys before = %v", keys)
	}

	before.Stop()
	if _, err := os.Stat(filepath.Dir(path)); err != nil {
		t.Fatalf("the socket's folder went with the old host: %v", err)
	}
	after := startChannelHost(ctx, cfg, db, channelsTestBroker(t, db, creds...), nil, dir)
	defer after.Stop()
	if !after.Owner() {
		t.Fatal("the new host does not serve")
	}
	after.Reconcile(ctx)
	if keys := listKeysAt(t, path); len(keys) != 1 || keys[0].Comment != "homelab" {
		t.Fatalf("keys after the restart = %v", keys)
	}
	if problems, _ := db.ListSSHSocketProblems(ctx); len(problems) != 0 {
		t.Fatalf("problems = %+v", problems)
	}
}

// A host that takes over while another process is spawning an agent, whose
// execution is recorded and which has not been given its environment yet,
// does not take it for one of an older Legato.
func TestAnAgentBeingSpawnedAsAHostTakesOverIsNotTakenForAnOldOne(t *testing.T) {
	dir := shortDir(t)
	db := channelsTestDB(t)
	cfg, creds := sshChannelsConfig(t)
	ctx := context.Background()
	spawner := startChannelHost(ctx, cfg, db, channelsTestBroker(t, db, creds...), nil, dir)
	spawner.Stop() // another process, which serves nothing
	spawner.Channels().PrepareSession("ex-mid")
	runningExecution(t, db, "ex-mid", time.Now().Add(-time.Second), true)

	host := startChannelHost(ctx, cfg, db, channelsTestBroker(t, db, creds...), nil, dir)
	defer host.Stop()
	host.Reconcile(ctx)
	env, err := spawner.Channels().SessionEnv(ctx, "t-ex-mid", "ex-mid")
	if err != nil {
		t.Fatal(err)
	}
	if keys := listKeysAt(t, env["SSH_AUTH_SOCK"]); len(keys) != 1 {
		t.Fatalf("keys = %v", keys)
	}
	if problems, _ := db.ListSSHSocketProblems(ctx); len(problems) != 0 {
		t.Fatalf("problems = %+v", problems)
	}
}

// A session that starts while the host reads what runs keeps its socket: the
// host does not take it for one that ended.
func TestASessionStartedDuringAReconcileKeepsItsSocket(t *testing.T) {
	dir := shortDir(t)
	db := channelsTestDB(t)
	cfg, creds := sshChannelsConfig(t)
	ctx := context.Background()
	host := startChannelHost(ctx, cfg, db, channelsTestBroker(t, db, creds...), nil, dir)
	defer host.Stop()
	started := make(chan error, 1)
	var once sync.Once
	list := func(ctx context.Context) ([]store.Execution, error) {
		running, err := db.ListRunningExecutions(ctx)
		once.Do(func() {
			go func() {
				host.Channels().PrepareSession("ex-new")
				runningExecution(t, db, "ex-new", time.Now(), true)
				_, err := host.Channels().SessionEnv(ctx, "t-ex-new", "ex-new")
				started <- err
			}()
			// Time for the spawn to open its socket before the old list is
			// used; it waits for the Reconcile instead.
			select {
			case err := <-started:
				started <- err
			case <-time.After(300 * time.Millisecond):
			}
		})
		return running, err
	}
	host.serveMu.Lock()
	host.listRunning = list
	host.serveMu.Unlock()

	host.Reconcile(ctx)
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	listKeysAt(t, host.Channels().SSHSocketPath("ex-new"))
}

// An agent started before sockets had folders names the flat path. Outside
// the sandbox it sees that path made again, so it is served there; inside,
// it bound the dead socket itself, so it is recorded for Attention.
func TestAnAgentGivenAFlatSocketPathIsServedThereOrFlagged(t *testing.T) {
	dir := shortDir(t)
	db := channelsTestDB(t)
	cfg, creds := sshChannelsConfig(t)
	ctx := context.Background()
	bus := events.New()
	changed := bus.Subscribe(events.EventCredentialChannelsChanged)
	runningExecution(t, db, "ex-plain", time.Now().Add(-time.Hour), false)
	runningExecution(t, db, "ex-box", time.Now().Add(-time.Hour), true)
	host := startChannelHost(ctx, cfg, db, channelsTestBroker(t, db, creds...), bus, dir)
	defer host.Stop()
	host.Reconcile(ctx)

	if keys := listKeysAt(t, host.Channels().LegacySSHSocketPath("ex-plain")); len(keys) != 1 {
		t.Fatalf("flat path keys = %v", keys)
	}
	listKeysAt(t, host.Channels().SSHSocketPath("ex-box"))
	flagged := func(when string) {
		t.Helper()
		problems, err := db.ListSSHSocketProblems(ctx)
		if err != nil || len(problems) != 1 || problems[0].ExecutionID != "ex-box" || !strings.Contains(problems[0].Problem, "Reload the agent") {
			t.Fatalf("%s: problems = %+v, %v", when, problems, err)
		}
	}
	flagged("first host")
	select {
	case <-changed:
	case <-time.After(5 * time.Second):
		t.Fatal("no change published for Attention")
	}

	// Another restart: the folders the first host made do not make these
	// agents new ones. The flat path is served again, the flag stays.
	host.Stop()
	host = startChannelHost(ctx, cfg, db, channelsTestBroker(t, db, creds...), bus, dir)
	defer host.Stop()
	host.Reconcile(ctx)
	if keys := listKeysAt(t, host.Channels().LegacySSHSocketPath("ex-plain")); len(keys) != 1 {
		t.Fatalf("flat path keys after a second restart = %v", keys)
	}
	flagged("second host")

	// Once the agent ends, both sockets go.
	_ = db.TerminalizeExecution(ctx, "ex-plain", store.ExecutionSucceeded)
	host.Reconcile(ctx)
	if _, err := os.Stat(host.Channels().LegacySSHSocketPath("ex-plain")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the flat socket of an ended agent is still there: %v", err)
	}
	if entries, _ := filepath.Glob(filepath.Join(dir, sshSocketDirName, "ex-plain*")); len(entries) != 0 {
		t.Fatalf("left of an ended agent: %v", entries)
	}
}

// A path the host cannot serve is recorded, and cleared once it can.
func TestASocketTheHostCannotServeIsRecordedUntilItCan(t *testing.T) {
	dir := shortDir(t)
	db := channelsTestDB(t)
	cfg, creds := sshChannelsConfig(t)
	ctx := context.Background()
	// Something else serves the path before the host starts, which looks at
	// once, on its own goroutine.
	path := filepath.Join(dir, sshSocketDirName, "ex-taken", service.SSHSocketName)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	stranger, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	runningExecution(t, db, "ex-taken", time.Now(), true)
	host := startChannelHost(ctx, cfg, db, channelsTestBroker(t, db, creds...), nil, dir)
	defer host.Stop()
	host.Reconcile(ctx)
	problems, _ := db.ListSSHSocketProblems(ctx)
	if len(problems) != 1 || problems[0].ExecutionID != "ex-taken" || !strings.Contains(problems[0].Problem, path) {
		t.Fatalf("problems = %+v", problems)
	}

	stranger.Close()
	host.Reconcile(ctx)
	if problems, _ := db.ListSSHSocketProblems(ctx); len(problems) != 0 {
		t.Fatalf("problems once served = %+v", problems)
	}
	if keys := listKeysAt(t, path); len(keys) != 1 {
		t.Fatalf("keys = %v", keys)
	}
}

func TestASessionSpawnedByTheHostHasItsSocketAtOnce(t *testing.T) {
	dir := shortDir(t)
	db := channelsTestDB(t)
	t.Setenv("CH_SSH_KEY", sshTestKey(t))
	creds := []config.CredentialConfig{{Name: "homelab", Secret: "env://CH_SSH_KEY", Profile: "ssh", Type: "keypair"}}
	ctx := context.Background()
	_ = db.CreateExecution(ctx, store.Execution{ID: "ex-new", Kind: store.ExecutionInteractive, Status: store.ExecutionRunning, TaskID: "t1", ExecutionTaskID: "t1", StartedAt: time.Now().UTC()})
	host := startChannelHost(ctx, &config.Config{Credentials: creds}, db, channelsTestBroker(t, db, creds...), nil, dir)
	defer host.Stop()
	env, err := host.Channels().SessionEnv(ctx, "t1", "ex-new")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("unix", env["SSH_AUTH_SOCK"])
	if err != nil {
		t.Fatalf("socket not open when the session starts: %v", err)
	}
	conn.Close()
}

func TestNoChannelCredentialsMeansNoHost(t *testing.T) {
	t.Parallel()
	dir := shortDir(t)
	db := channelsTestDB(t)
	host := startChannelHost(context.Background(), &config.Config{}, db, channelsTestBroker(t, db), nil, dir)
	defer host.Stop()
	if host.Owner() || readProxyURL(dir) != "" {
		t.Fatal("a host started with nothing to serve")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("files made: %v", entries)
	}
}

func TestTheHostAsksForEndedSessionsWhileItServes(t *testing.T) {
	dir := shortDir(t)
	db := channelsTestDB(t)
	t.Setenv("CH_SSH_KEY", sshTestKey(t))
	creds := []config.CredentialConfig{{Name: "homelab", Secret: "env://CH_SSH_KEY", Profile: "ssh", Type: "keypair"}}
	ctx := context.Background()
	_ = db.CreateExecution(ctx, store.Execution{ID: "ex-gone", Kind: store.ExecutionInteractive, Status: store.ExecutionRunning, TaskID: "t1", ExecutionTaskID: "t1", StartedAt: time.Now().UTC()})
	host := startChannelHost(ctx, &config.Config{Credentials: creds}, db, channelsTestBroker(t, db, creds...), nil, dir)
	defer host.Stop()
	host.Reconcile(ctx)
	if _, err := os.Stat(host.Channels().SSHSocketPath("ex-gone")); err != nil {
		t.Fatalf("no socket while the session runs: %v", err)
	}
	// The agent service finds the session gone and ends its execution.
	host.mu.Lock()
	host.lastSessionCheck = time.Time{}
	host.reconcileSessions = func(ctx context.Context) error {
		return db.TerminalizeExecution(ctx, "ex-gone", store.ExecutionLost)
	}
	host.mu.Unlock()
	host.Reconcile(ctx)
	if _, err := os.Stat(host.Channels().SSHSocketPath("ex-gone")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the socket of a lost session is still there: %v", err)
	}
}

type envSetter struct {
	service.AgentService
	provider service.SessionEnvProvider
}

func (e *envSetter) SetSessionEnv(p service.SessionEnvProvider) { e.provider = p }

func TestSessionsAreGivenTheChannelsEvenWithNoChannelCredentials(t *testing.T) {
	t.Parallel()
	db := channelsTestDB(t)
	agents := &envSetter{}
	giveSessionsChannels(agents, service.NewCredentialChannels(channelsTestBroker(t, db), service.CredentialChannelsOptions{}))
	if agents.provider == nil {
		t.Fatal("no session environment: OP_SERVICE_ACCOUNT_TOKEN would reach agents")
	}
}

func TestAHostProcessDropsTheTokenFromItsOwnEnvironment(t *testing.T) {
	t.Setenv("OP_SERVICE_ACCOUNT_TOKEN", "ops_inherited")
	t.Setenv("LEGATO_SECRETS_PASSPHRASE", "words")
	dropSecretEnv()
	for _, name := range []string{"OP_SERVICE_ACCOUNT_TOKEN", "LEGATO_SECRETS_PASSPHRASE"} {
		if _, ok := os.LookupEnv(name); ok {
			t.Errorf("%s still set: a tmux server Legato starts would inherit it", name)
		}
	}
}

func TestAnIdentityAgentInSSHConfigIsWarnedAbout(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		out  string
		warn bool
	}{
		"1Password for every host": {"user cameron\nidentityagent /home/cameron/.1password/agent.sock\nport 22\n", true},
		"none":                     {"identityagent none\n", true},
		"SSH_AUTH_SOCK":            {"identityagent SSH_AUTH_SOCK\n", false},
		"the session's own":        {"identityagent $SSH_AUTH_SOCK\n", false},
		"not set":                  {"user cameron\nport 22\n", false},
	} {
		got := sshAgentOverride(func(env []string) ([]byte, error) {
			found := false
			for _, e := range env {
				found = found || strings.HasPrefix(e, "LEGATO_EXECUTION_ID=")
			}
			if !found {
				t.Errorf("%s: ssh -G ran without LEGATO_EXECUTION_ID, as no agent session would", name)
			}
			return []byte(tc.out), nil
		})
		if (got != "") != tc.warn {
			t.Errorf("%s: warning %q, want one %v", name, got, tc.warn)
		}
		if tc.warn && !strings.Contains(got, "~/.ssh/config") {
			t.Errorf("%s: %q does not say what to change", name, got)
		}
		if tc.warn && !strings.Contains(got, "https://cpave3.github.io/legato/security/credentials-setup/") {
			t.Errorf("%s: %q does not point at the guide to setting up credentials", name, got)
		}
	}
	if got := sshAgentOverride(func([]string) ([]byte, error) { return nil, errors.New("no ssh") }); got != "" {
		t.Errorf("no ssh: %q", got)
	}
}

func TestAProxyOnPortZeroKeepsItsPortAcrossARestart(t *testing.T) {
	t.Parallel()
	db := channelsTestDB(t)
	first, err := listenProxy(context.Background(), db, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := first.Addr().(*net.TCPAddr).Port
	first.Close()

	again, err := listenProxy(context.Background(), db, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if got := again.Addr().(*net.TCPAddr).Port; got != port {
		t.Fatalf("port after the restart = %d, want %d", got, port)
	}
}

func TestAProxyWhoseRememberedPortIsTakenGetsAnother(t *testing.T) {
	t.Parallel()
	db := channelsTestDB(t)
	first, _ := listenProxy(context.Background(), db, "127.0.0.1:0")
	defer first.Close() // still held: the remembered port is busy
	other, err := listenProxy(context.Background(), db, "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if other.Addr().(*net.TCPAddr).Port == first.Addr().(*net.TCPAddr).Port {
		t.Fatal("same port twice")
	}
}

func TestAProxyWithAFixedPortUsesIt(t *testing.T) {
	t.Parallel()
	db := channelsTestDB(t)
	probe, _ := net.Listen("tcp", "127.0.0.1:0")
	fixed := probe.Addr().String()
	probe.Close()
	ln, err := listenProxy(context.Background(), db, fixed)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if ln.Addr().String() != fixed {
		t.Fatalf("listening at %s, want %s", ln.Addr(), fixed)
	}
}
