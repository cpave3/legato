package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

func TestDiscoverChimeraVerifiesAndPersistsExactTaskSession(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	instancesDir := filepath.Join(home, ".chimera", "instances")
	if err := os.MkdirAll(instancesDir, 0o755); err != nil {
		t.Fatal(err)
	}

	chimeraServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/instance":
			fmt.Fprint(w, `{"pid":123,"cwd":"/repo","version":"test"}`)
		case "/v1/sessions/TASK-42":
			fmt.Fprint(w, `{"id":"TASK-42","name":"TASK-42"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(chimeraServer.Close)

	writeChimeraLockfile(t, instancesDir, "wrong.json", "OTHER", chimeraServer.URL)
	writeChimeraLockfile(t, instancesDir, "match.json", "TASK-42", chimeraServer.URL)

	svc, s, publisher := newDiscoveryTestService(t)
	createTask(t, s, "TASK-42")
	if err := s.InsertAgentSession(context.Background(), store.AgentSession{
		TaskID: "TASK-42", TmuxSession: "legato-TASK-42", AgentKind: "chimera", Status: "running",
	}); err != nil {
		t.Fatal(err)
	}

	if err := svc.DiscoverChimera(context.Background(), "TASK-42"); err != nil {
		t.Fatal(err)
	}
	session, err := s.GetAgentSessionByTaskID(context.Background(), "TASK-42")
	if err != nil {
		t.Fatal(err)
	}
	if session.ChimeraSessionID == nil || *session.ChimeraSessionID != "TASK-42" {
		t.Fatalf("session ID = %v", session.ChimeraSessionID)
	}
	if session.ChimeraEndpoint == nil || *session.ChimeraEndpoint != chimeraServer.URL {
		t.Fatalf("endpoint = %v", session.ChimeraEndpoint)
	}
	if len(publisher.discoveries) != 1 || publisher.discoveries[0] != "TASK-42" {
		t.Fatalf("discovery events = %v", publisher.discoveries)
	}
}

func TestDiscoverChimeraMatchesByNameWithRandomSessionID(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	instancesDir := filepath.Join(home, ".chimera", "instances")
	if err := os.MkdirAll(instancesDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Simulate the collision case: Chimera generated a random session ID
	// but preserved the session name (task ID). Discovery should match by
	// name, not by exact session ID.
	chimeraServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/instance":
			fmt.Fprint(w, `{"pid":123,"cwd":"/repo","version":"test"}`)
		case "/v1/sessions/01KZTTNR9GKBTSF9BSRXP4Y1MT":
			fmt.Fprint(w, `{"id":"01KZTTNR9GKBTSF9BSRXP4Y1MT","name":"TASK-42"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(chimeraServer.Close)

	writeChimeraLockfile(t, instancesDir, "match.json", "01KZTTNR9GKBTSF9BSRXP4Y1MT", chimeraServer.URL)

	svc, s, publisher := newDiscoveryTestService(t)
	createTask(t, s, "TASK-42")
	if err := s.InsertAgentSession(context.Background(), store.AgentSession{
		TaskID: "TASK-42", TmuxSession: "legato-TASK-42", AgentKind: "chimera", Status: "running",
	}); err != nil {
		t.Fatal(err)
	}

	if err := svc.DiscoverChimera(context.Background(), "TASK-42"); err != nil {
		t.Fatal(err)
	}
	session, err := s.GetAgentSessionByTaskID(context.Background(), "TASK-42")
	if err != nil {
		t.Fatal(err)
	}
	// The lockfile's actual session ID (random) is persisted, not the task ID.
	if session.ChimeraSessionID == nil || *session.ChimeraSessionID != "01KZTTNR9GKBTSF9BSRXP4Y1MT" {
		t.Fatalf("session ID = %v", session.ChimeraSessionID)
	}
	if session.ChimeraEndpoint == nil || *session.ChimeraEndpoint != chimeraServer.URL {
		t.Fatalf("endpoint = %v", session.ChimeraEndpoint)
	}
	if len(publisher.discoveries) != 1 || publisher.discoveries[0] != "TASK-42" {
		t.Fatalf("discovery events = %v", publisher.discoveries)
	}
}

func TestInvalidateChimeraBindingRoutesSubsequentMessagesThroughTmux(t *testing.T) {
	t.Parallel()
	svc, s, _ := newDiscoveryTestService(t)
	ctx := context.Background()
	createTask(t, s, "TASK-42")
	sessionID, err := s.InsertAgentSessionReturningID(ctx, store.AgentSession{
		TaskID: "TASK-42", TmuxSession: "legato-TASK-42", AgentKind: "chimera", Status: "running",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateChimeraDiscoveryForSession(ctx, sessionID, "chimera-old", "http://127.0.0.1:1"); err != nil {
		t.Fatal(err)
	}

	invalidator := svc.(ChimeraBindingInvalidator)
	cleared, err := invalidator.InvalidateChimeraBinding(ctx, sessionID, "chimera-old", "http://127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	if !cleared {
		t.Fatal("binding was not invalidated")
	}
	mt := svc.(*agentService).tmux.(*mockTmux)
	mt.mu.Lock()
	mt.sessions["legato-TASK-42"] = true
	mt.paneCommands = map[string]string{"legato-TASK-42": "chimera"}
	mt.mu.Unlock()
	if err := svc.SendMessage(ctx, "TASK-42", "continue in tmux"); err != nil {
		t.Fatal(err)
	}

	if got := mt.sentMultilineFor("legato-TASK-42"); len(got) != 1 || got[0] != "continue in tmux" {
		t.Fatalf("tmux messages = %v", got)
	}
}

func TestDiscoverChimeraDoesNotAttachToReplacementAgent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	instancesDir := filepath.Join(home, ".chimera", "instances")
	if err := os.MkdirAll(instancesDir, 0o755); err != nil {
		t.Fatal(err)
	}

	verificationStarted := make(chan struct{})
	continueVerification := make(chan struct{})
	// A discovery loop left running by an earlier test can find this
	// lockfile too, so the instance may be asked more than once.
	var started sync.Once
	chimeraServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/instance":
			started.Do(func() { close(verificationStarted) })
			<-continueVerification
			fmt.Fprint(w, `{"pid":123}`)
		case "/v1/sessions/TASK-42":
			fmt.Fprint(w, `{"id":"TASK-42","name":"TASK-42"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(chimeraServer.Close)
	writeChimeraLockfile(t, instancesDir, "match.json", "TASK-42", chimeraServer.URL)

	svc, s, publisher := newDiscoveryTestService(t)
	createTask(t, s, "TASK-42")
	if err := s.InsertAgentSession(context.Background(), store.AgentSession{
		TaskID: "TASK-42", TmuxSession: "old", AgentKind: "chimera", Status: "running",
	}); err != nil {
		t.Fatal(err)
	}

	discoveryDone := make(chan error, 1)
	go func() { discoveryDone <- svc.DiscoverChimera(context.Background(), "TASK-42") }()
	<-verificationStarted
	if err := s.UpdateAgentSessionStatus(context.Background(), "TASK-42", "dead"); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertAgentSession(context.Background(), store.AgentSession{
		TaskID: "TASK-42", TmuxSession: "replacement", AgentKind: "chimera", Status: "running",
	}); err != nil {
		t.Fatal(err)
	}
	close(continueVerification)

	if err := <-discoveryDone; !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("DiscoverChimera() error = %v, want stale-session failure", err)
	}
	session, err := s.GetAgentSessionByTaskID(context.Background(), "TASK-42")
	if err != nil {
		t.Fatal(err)
	}
	if session.TmuxSession != "replacement" || session.ChimeraEndpoint != nil {
		t.Fatalf("replacement session was mutated: %#v", session)
	}
	if len(publisher.discoveries) != 0 {
		t.Fatalf("stale discovery published events: %v", publisher.discoveries)
	}
}

func TestDiscoverChimeraFailsClosedWithoutUniqueVerifiedCandidate(t *testing.T) {
	tests := []struct {
		name      string
		lockfiles func(t *testing.T, dir string)
		wantErr   error
	}{
		{
			name: "no matching session",
			lockfiles: func(t *testing.T, dir string) {
				writeChimeraLockfile(t, dir, "other.json", "OTHER", "http://127.0.0.1:1")
			},
			wantErr: ErrChimeraDiscoveryNotFound,
		},
		{
			name: "non-loopback endpoint",
			lockfiles: func(t *testing.T, dir string) {
				writeChimeraLockfile(t, dir, "remote.json", "TASK-42", "http://192.0.2.1:8080")
			},
			wantErr: ErrChimeraDiscoveryNotFound,
		},
		{
			name: "dead endpoint",
			lockfiles: func(t *testing.T, dir string) {
				writeChimeraLockfile(t, dir, "dead.json", "TASK-42", "http://127.0.0.1:1")
			},
			wantErr: ErrChimeraDiscoveryNotFound,
		},
		{
			name: "redirected endpoint",
			lockfiles: func(t *testing.T, dir string) {
				target := newChimeraDiscoveryServer(t, "TASK-42", "TASK-42")
				redirect := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusTemporaryRedirect))
				t.Cleanup(redirect.Close)
				writeChimeraLockfile(t, dir, "redirect.json", "TASK-42", redirect.URL)
			},
			wantErr: ErrChimeraDiscoveryNotFound,
		},
		{
			name: "endpoint serves another session",
			lockfiles: func(t *testing.T, dir string) {
				server := newChimeraDiscoveryServer(t, "TASK-42", "OTHER")
				writeChimeraLockfile(t, dir, "wrong.json", "TASK-42", server.URL)
			},
			wantErr: ErrChimeraDiscoveryNotFound,
		},
		{
			name: "multiple verified endpoints",
			lockfiles: func(t *testing.T, dir string) {
				first := newChimeraDiscoveryServer(t, "TASK-42", "TASK-42")
				second := newChimeraDiscoveryServer(t, "TASK-42", "TASK-42")
				writeChimeraLockfile(t, dir, "first.json", "TASK-42", first.URL)
				writeChimeraLockfile(t, dir, "second.json", "TASK-42", second.URL)
			},
			wantErr: ErrChimeraDiscoveryAmbiguous,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			instancesDir := filepath.Join(home, ".chimera", "instances")
			if err := os.MkdirAll(instancesDir, 0o755); err != nil {
				t.Fatal(err)
			}
			tt.lockfiles(t, instancesDir)

			svc, s, publisher := newDiscoveryTestService(t)
			createTask(t, s, "TASK-42")
			if err := s.InsertAgentSession(context.Background(), store.AgentSession{
				TaskID: "TASK-42", TmuxSession: "legato-TASK-42", AgentKind: "chimera", Status: "running",
			}); err != nil {
				t.Fatal(err)
			}

			err := svc.DiscoverChimera(context.Background(), "TASK-42")
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("DiscoverChimera() error = %v, want %v", err, tt.wantErr)
			}
			session, err := s.GetAgentSessionByTaskID(context.Background(), "TASK-42")
			if err != nil {
				t.Fatal(err)
			}
			if session.ChimeraEndpoint != nil || session.ChimeraSessionID != nil {
				t.Fatalf("failed discovery mutated session: %#v", session)
			}
			if len(publisher.discoveries) != 0 {
				t.Fatalf("failed discovery published events: %v", publisher.discoveries)
			}
		})
	}
}

func newChimeraDiscoveryServer(t *testing.T, sessionID, sessionName string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/instance":
			fmt.Fprint(w, `{"pid":123,"cwd":"/repo","version":"test"}`)
		case "/v1/sessions/" + sessionID:
			fmt.Fprintf(w, `{"id":%q,"name":%q}`, sessionID, sessionName)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func newDiscoveryTestService(t *testing.T) (AgentService, *store.Store, *recordingPublisher) {
	t.Helper()
	s, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	publisher := &recordingPublisher{}
	svc := NewAgentService(s, newMockTmux(), t.TempDir(), AgentServiceOptions{EventBus: publisher})
	return svc, s, publisher
}

func writeChimeraLockfile(t *testing.T, dir, name, sessionID, endpoint string) {
	t.Helper()
	body := fmt.Sprintf(`{"pid":123,"sessionId":%q,"url":%q}`, sessionID, endpoint)
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestTheLaunchDiscoveryLoopStopsWhenItsAgentIsGone(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	instancesDir := filepath.Join(home, ".chimera", "instances")
	if err := os.MkdirAll(instancesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var asked atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	writeChimeraLockfile(t, instancesDir, "other.json", "SOMEONE-ELSE", server.URL)

	svc, s, _ := newDiscoveryTestService(t)
	createTask(t, s, "TASK-7")
	if err := s.InsertAgentSession(context.Background(), store.AgentSession{TaskID: "TASK-7", TmuxSession: "legato-TASK-7", AgentKind: "chimera", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		svc.(*agentService).discoverChimeraLockfile(context.Background(), "TASK-7", "TASK-7", nil)
		close(done)
	}()
	time.Sleep(700 * time.Millisecond)
	if err := s.UpdateAgentSessionStatus(context.Background(), "TASK-7", "dead"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the discovery loop kept polling for an agent that is gone")
	}
}

func TestLaunchDiscoveryStopsAtAnExistingBinding(t *testing.T) {
	t.Parallel()
	svc, s, _ := newDiscoveryTestService(t)
	ctx := context.Background()
	createTask(t, s, "bound")
	id, err := s.InsertAgentSessionReturningID(ctx, store.AgentSession{TaskID: "bound", AgentKind: "chimera", Status: "running"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateChimeraDiscoveryForSession(ctx, id, "mod", "http://127.0.0.1:1/secret"); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { svc.(*agentService).discoverChimeraLockfile(ctx, "bound", "bound", nil); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("poll did not stop at native binding")
	}
}

func TestModLaunchWaitsBeforeLockfileFallback(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := filepath.Join(os.Getenv("HOME"), ".chimera", "instances")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	server := newChimeraDiscoveryServer(t, "fallback", "wait")
	svc, s, _ := newDiscoveryTestService(t)
	a := svc.(*agentService)
	a.adapter = &nativeLaunchAdapter{fakeAdapter: fakeAdapter{name: "chimera"}}
	a.chimeraModWait = 200 * time.Millisecond
	createTask(t, s, "wait")
	if err := s.InsertAgentSession(context.Background(), store.AgentSession{TaskID: "wait", AgentKind: "chimera", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	writeChimeraLockfile(t, dir, "new.json", "fallback", server.URL)
	done := make(chan struct{})
	go func() { a.discoverChimeraLockfile(context.Background(), "wait", "wait", nil); close(done) }()
	select {
	case <-done:
		t.Fatal("lockfile fallback ran before mod wait")
	case <-time.After(80 * time.Millisecond):
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("fallback did not bind")
	}
	got, _ := s.GetAgentSessionByTaskID(context.Background(), "wait")
	if got.ChimeraSessionID == nil || *got.ChimeraSessionID != "fallback" {
		t.Fatalf("binding=%+v", got)
	}
}

func TestLateLockfileVerificationCannotReplaceModBinding(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := filepath.Join(os.Getenv("HOME"), ".chimera", "instances")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/instance" {
			once.Do(func() { close(started) })
			<-release
			fmt.Fprint(w, `{"pid":123}`)
			return
		}
		fmt.Fprint(w, `{"id":"legacy","name":"race"}`)
	}))
	defer server.Close()
	svc, s, _ := newDiscoveryTestService(t)
	createTask(t, s, "race")
	id, err := s.InsertAgentSessionReturningID(context.Background(), store.AgentSession{TaskID: "race", AgentKind: "chimera", Status: "running"})
	if err != nil {
		t.Fatal(err)
	}
	writeChimeraLockfile(t, dir, "new.json", "legacy", server.URL)
	done := make(chan error, 1)
	go func() { done <- svc.DiscoverChimera(context.Background(), "race") }()
	<-started
	if err := s.UpdateChimeraDiscoveryForSession(context.Background(), id, "mod", "http://127.0.0.1:1/secret"); err != nil {
		t.Fatal(err)
	}
	close(release)
	<-done
	got, _ := s.GetAgentSessionByTaskID(context.Background(), "race")
	if got.ChimeraSessionID == nil || *got.ChimeraSessionID != "mod" {
		t.Fatalf("binding=%+v", got)
	}
}

func TestChimeraDiscoveryUsesPrivateSecretAndSupportsOlderServers(t *testing.T) {
	for _, prefix := range []string{"/launch-secret", ""} {
		t.Run("prefix="+prefix, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			dir := filepath.Join(os.Getenv("HOME"), ".chimera", "instances")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			delivered := make(chan string, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case prefix + "/v1/instance":
					fmt.Fprint(w, `{"pid":123}`)
				case prefix + "/v1/sessions/conversation":
					fmt.Fprint(w, `{"id":"conversation","name":"private"}`)
				case prefix + "/v1/sessions/conversation/messages":
					delivered <- r.URL.Path
					fmt.Fprint(w, `{}`)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			svc, s, _ := newDiscoveryTestService(t)
			ctx := context.Background()
			createTask(t, s, "private")
			id, err := s.InsertAgentSessionReturningID(ctx, store.AgentSession{TaskID: "private", AgentKind: "chimera", Status: "running"})
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "secret")
			if err := os.WriteFile(path, []byte("launch-secret"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := s.SetChimeraLaunchSecret(ctx, id, "launch-secret", path); err != nil {
				t.Fatal(err)
			}
			writeChimeraLockfile(t, dir, "instance.json", "conversation", server.URL)
			if err := svc.DiscoverChimera(ctx, "private"); err != nil {
				t.Fatal(err)
			}
			got, _ := s.GetAgentSessionByTaskID(ctx, "private")
			if got.ChimeraEndpoint == nil || *got.ChimeraEndpoint != server.URL+prefix {
				t.Fatalf("binding=%+v", got)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatalf("bootstrap file remains: %v", err)
			}
			secret, _, err := s.GetChimeraLaunchSecret(ctx, id)
			if err != nil || secret != "launch-secret" {
				t.Fatal("secret not retained for recovery")
			}
			if err := svc.(*agentService).QueueMessage(ctx, "private", "continue"); err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-delivered:
				if got != prefix+"/v1/sessions/conversation/messages" {
					t.Fatal(got)
				}
			case <-time.After(time.Second):
				t.Fatal("message missed secret endpoint")
			}
			if changed, err := svc.(NativeDowngrader).DowngradeToTmux(ctx, id, "conversation", server.URL+prefix); err != nil || !changed {
				t.Fatalf("downgrade changed=%v err=%v", changed, err)
			}
			if n := svc.(NativeEndpointRecoverer).RecoverNativeEndpoints(ctx); n != 0 {
				t.Fatalf("recovery undid a deliberate downgrade: %d", n)
			}
			if err := svc.DiscoverChimera(WithOperatorUpgrade(ctx), "private"); err != nil {
				t.Fatalf("upgrade failed: %v", err)
			}
			upgraded, _ := s.GetAgentSessionByTaskID(ctx, "private")
			if upgraded.NativeOff || upgraded.ChimeraEndpoint == nil || *upgraded.ChimeraEndpoint != server.URL+prefix {
				t.Fatalf("upgrade binding=%+v", upgraded)
			}
		})
	}
}
