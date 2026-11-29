package cli_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/broker"
	"github.com/cpave3/legato/internal/service"
)

func TestHostBrokerKeepsClaudeControlCredentialsOutOfRelay(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedColumns(t, s)
	execID, token := brokerSession(t, s, "host-claude")
	// brokerSession normally seeds a generic shell; the bridge must refuse it.
	h := cli.NewBrokerHandler(s, cli.BrokerDeps{})
	if _, err := call(h, token, "claude.bridge.poll", map[string]any{"relay_id": "relay-1"}); code(err) != "forbidden" {
		t.Fatalf("non-Claude caller: %v", err)
	}
	_ = execID
}

func TestHostOwnedClaudeRelayAnnouncesOnlyPublicEndpoint(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedRunningClaudeAgent(t, s, "host-claude")
	session, _ := s.GetAgentSessionByTaskID(context.Background(), "host-claude")
	linkNativeTestExecution(t, s, session)
	token := "lgb_claude_relay"
	if err := s.SetExecutionBrokerToken(context.Background(), "native-host-claude", service.HashBrokerToken(token)); err != nil {
		t.Fatal(err)
	}
	h := cli.NewBrokerHandler(s, cli.BrokerDeps{ClaudeRuntimeDir: t.TempDir()})
	raw, err := call(h, token, "claude.bridge.poll", map[string]any{"relay_id": "relay-1"})
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(raw)
	var out struct {
		Generation string `json:"generation"`
		Commands   []struct {
			Line string `json:"line"`
		} `json:"commands"`
	}
	if err := json.Unmarshal(payload, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Commands) != 1 {
		t.Fatalf("commands=%s", payload)
	}
	var ready struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal([]byte(out.Commands[0].Line), &ready); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(ready.URL)
	if err != nil || u.User != nil {
		t.Fatalf("ready contains credentials")
	}
	session, _ = s.GetAgentSessionByTaskID(context.Background(), "host-claude")
	if session.ChimeraEndpoint == nil {
		t.Fatal("missing host binding")
	}
	control, _ := url.Parse(*session.ChimeraEndpoint)
	password, _ := control.User.Password()
	if password == "" || strings.Contains(string(payload), password) {
		t.Fatal("host key missing or leaked")
	}
	resp, err := http.Get(ready.URL + "/v1/instance")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("public control=%d", resp.StatusCode)
	}
	incidents, err := s.ListNativeSecurityIncidents(context.Background())
	if err != nil || len(incidents) != 1 || incidents[0].ExecutionID != "native-host-claude" {
		t.Fatalf("refusal incident=%v %v", incidents, err)
	}
	publicSession, err := call(h, token, "endpoint.session", nil)
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(publicSession)
	if strings.Contains(string(encoded), password) {
		t.Fatal("endpoint.session leaked key")
	}
	if _, err := call(h, token, "endpoint.bind", map[string]string{"endpoint": "http://127.0.0.1:12345/evil"}); code(err) != "forbidden" {
		t.Fatalf("agent replaced authority: %v", err)
	}
	_, _ = h(context.Background(), broker.Request{Token: token, Op: "claude.bridge.close", Args: json.RawMessage(`{"relay_id":"relay-1"}`)})
}

func TestClaudeRelayReconnectsAfterItsHostRestarts(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	owner := seedRunningClaudeAgent(t, s, "reconnect-claude")
	linkNativeTestExecution(t, s, owner)
	token := "lgb_reconnect_claude"
	if err := s.SetExecutionBrokerToken(context.Background(), "native-reconnect-claude", service.HashBrokerToken(token)); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(t.TempDir(), "broker.sock")
	deps := cli.BrokerDeps{ClaudeRuntimeDir: t.TempDir()}
	server, err := broker.Listen(socket, cli.NewBrokerHandler(s, deps))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = server.Close() }()
	reader, writer := io.Pipe()
	defer reader.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { err := cli.RunClaudeRelay(ctx, socket, token, writer); writer.CloseWithError(err); done <- err }()
	lines := make(chan string, 8)
	go func() {
		scanner := bufio.NewScanner(reader)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()
	ready := func() string {
		t.Helper()
		select {
		case line := <-lines:
			var r struct{ Type, URL string }
			if err := json.Unmarshal([]byte(line), &r); err != nil || r.Type != "ready" {
				t.Fatalf("ready=%s %v", line, err)
			}
			return r.URL
		case <-time.After(10 * time.Second):
			t.Fatal("relay never announced host")
			return ""
		}
	}
	first := ready()
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}
	server, err = broker.Listen(socket, cli.NewBrokerHandler(s, deps))
	if err != nil {
		t.Fatal(err)
	}
	second := ready()
	if first == second {
		t.Fatal("replacement host reused generation")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("relay did not stop")
	}
}

func TestReplacementClaudeRelayRespectsLeaseHandover(t *testing.T) {
	t.Parallel()
	for _, live := range []bool{false, true} {
		name := "abandoned"
		if live {
			name = "live"
		}
		t.Run(name, func(t *testing.T) {
			s := newTestStore(t)
			owner := seedRunningClaudeAgent(t, s, "handover-claude")
			linkNativeTestExecution(t, s, owner)
			token := "lgb_handover_claude"
			if err := s.SetExecutionBrokerToken(context.Background(), "native-handover-claude", service.HashBrokerToken(token)); err != nil {
				t.Fatal(err)
			}
			socket := filepath.Join(t.TempDir(), "broker.sock")
			server, err := broker.Listen(socket, cli.NewBrokerHandler(s, cli.BrokerDeps{ClaudeRuntimeDir: t.TempDir()}))
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			if err := broker.Call(context.Background(), socket, token, "claude.bridge.poll", map[string]string{"relay_id": "abandoned-child"}, nil); err != nil {
				t.Fatal(err)
			}
			first, err := s.NativeBridgeRegistration(context.Background(), owner.ID)
			if err != nil {
				t.Fatal(err)
			}
			// An abandoned child cannot close its bridge; a live child keeps its lease.
			reader, writer := io.Pipe()
			defer reader.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			heartbeatErrors := make(chan error, 1)
			if live {
				go func() {
					ticker := time.NewTicker(time.Second)
					defer ticker.Stop()
					for {
						select {
						case <-ctx.Done():
							return
						case <-ticker.C:
							if err := broker.Call(ctx, socket, token, "claude.bridge.poll", map[string]string{"relay_id": "abandoned-child"}, nil); err != nil {
								if ctx.Err() == nil {
									heartbeatErrors <- err
								}
								return
							}
						}
					}
				}()
			}
			started := time.Now()
			done := make(chan error, 1)
			go func() {
				err := cli.RunClaudeRelay(ctx, socket, token, writer)
				writer.CloseWithError(err)
				done <- err
			}()
			ready := make(chan string, 1)
			go func() {
				scanner := bufio.NewScanner(reader)
				if scanner.Scan() {
					ready <- scanner.Text()
				}
				_, _ = io.Copy(io.Discard, reader)
			}()
			select {
			case line := <-ready:
				if live {
					t.Fatal("replacement stole a live relay lease")
				}
				var announcement struct{ Type, URL string }
				if err := json.Unmarshal([]byte(line), &announcement); err != nil || announcement.Type != "ready" {
					t.Fatalf("replacement announcement = %q: %v", line, err)
				}
				registration, err := s.NativeBridgeRegistration(context.Background(), owner.ID)
				if err != nil || registration.PublicEndpoint != announcement.URL || registration.Generation == first.Generation {
					t.Fatalf("replacement bridge = %+v, %v", registration, err)
				}
				resp, err := http.Get(boundEndpoint(t, s, "handover-claude") + "/v1/sessions/handover-claude")
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("replacement panel snapshot = %d", resp.StatusCode)
				}
			case err := <-heartbeatErrors:
				t.Fatalf("original relay stopped working: %v", err)
			case err := <-done:
				if !live {
					t.Fatalf("replacement exited before lease handover: %v", err)
				}
				var refusal *broker.Error
				if !errors.As(err, &refusal) || refusal.Code != "conflict" {
					t.Fatalf("replacement failure = %v, want ownership conflict", err)
				}
				if time.Since(started) < 15*time.Second {
					t.Fatal("replacement did not wait for the handover window")
				}
				registration, err := s.NativeBridgeRegistration(context.Background(), owner.ID)
				if err != nil || registration != first {
					t.Fatalf("live relay authority changed: %+v, %v", registration, err)
				}
				if err := broker.Call(context.Background(), socket, token, "claude.bridge.poll", map[string]string{"relay_id": "abandoned-child"}, nil); err != nil {
					t.Fatalf("live relay cannot poll after replacement exits: %v", err)
				}
				return
			case <-time.After(25 * time.Second):
				t.Fatal("replacement did not acquire the abandoned bridge")
			}
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("replacement did not stop")
			}
		})
	}
}
