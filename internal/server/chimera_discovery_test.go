package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

type chimeraDiscoveryAgentFake struct {
	service.AgentService
	session         *store.AgentSession
	sessionErr      error
	discoverErr     error
	discovered      string
	invalidateErr   error
	cleared         bool
	invalidatedID   int
	invalidatedSID  string
	invalidatedAddr string
	keptOnTmux      bool
}

func (f *chimeraDiscoveryAgentFake) GetAgentSession(context.Context, string) (*store.AgentSession, error) {
	return f.session, f.sessionErr
}

func (f *chimeraDiscoveryAgentFake) DiscoverChimera(_ context.Context, taskID string) error {
	f.discovered = taskID
	return f.discoverErr
}

func (f *chimeraDiscoveryAgentFake) InvalidateChimeraBinding(_ context.Context, agentSessionID int, sessionID, endpoint string) (bool, error) {
	f.invalidatedID = agentSessionID
	f.invalidatedSID = sessionID
	f.invalidatedAddr = endpoint
	return f.cleared, f.invalidateErr
}

// DowngradeToTmux is the person's downgrade: the same exact-match clear,
// which a restart then leaves alone.
func (f *chimeraDiscoveryAgentFake) DowngradeToTmux(ctx context.Context, agentSessionID int, sessionID, endpoint string) (bool, error) {
	f.keptOnTmux = true
	return f.InvalidateChimeraBinding(ctx, agentSessionID, sessionID, endpoint)
}

func TestChimeraDiscoverEndpointRequiresAgentService(t *testing.T) {
	t.Parallel()
	server := New(nil, nil, nil, ":0")
	request := httptest.NewRequest(http.MethodPost, "/api/agents/TASK-42/chimera/discover", nil)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestChimeraDiscoverEndpointUpgradesActiveChimeraAgent(t *testing.T) {
	t.Parallel()
	agents := &chimeraDiscoveryAgentFake{session: &store.AgentSession{TaskID: "TASK-42", AgentKind: "chimera", Status: "running"}}
	server := New(nil, agents, nil, ":0")
	request := httptest.NewRequest(http.MethodPost, "/api/agents/TASK-42/chimera/discover", nil)
	response := httptest.NewRecorder()

	server.Handler().ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if agents.discovered != "TASK-42" {
		t.Fatalf("discovered task = %q", agents.discovered)
	}
	if response.Body.String() != "{\"task_id\":\"TASK-42\",\"upgraded\":true}\n" {
		t.Fatalf("body=%s", response.Body.String())
	}
}

func TestChimeraDowngradeEndpointClearsCurrentBindingAndBroadcasts(t *testing.T) {
	t.Parallel()
	endpoint := "http://127.0.0.1:1234"
	sessionID := "chimera-session"
	agents := &chimeraDiscoveryAgentFake{
		session: &store.AgentSession{ID: 17, TaskID: "TASK-42", Status: "running", ChimeraEndpoint: &endpoint, ChimeraSessionID: &sessionID},
		cleared: true,
	}
	server := New(nil, agents, nil, ":0")
	messages := make(chan WSMessage, 1)
	client := &wsClient{sendFn: func(message WSMessage) { messages <- message }}
	server.hub.add(client)
	defer server.hub.remove(client)

	request := httptest.NewRequest(http.MethodPost, "/api/agents/TASK-42/chimera/downgrade", nil)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if !agents.keptOnTmux {
		t.Fatal("the downgrade was not kept for a restart")
	}
	if agents.invalidatedID != 17 || agents.invalidatedSID != sessionID || agents.invalidatedAddr != endpoint {
		t.Fatalf("invalidated id=%d session=%q endpoint=%q", agents.invalidatedID, agents.invalidatedSID, agents.invalidatedAddr)
	}
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for {
		select {
		case message := <-messages:
			if message.Type == MsgAgentsChanged {
				return
			}
		case <-timer.C:
			t.Fatal("agents_changed was not broadcast")
		}
	}
}

func TestChimeraDowngradeEndpointRejectsAlreadyTmuxAndChangedBinding(t *testing.T) {
	t.Parallel()
	endpoint := "http://127.0.0.1:1234"
	sessionID := "chimera-session"
	tests := []struct {
		name   string
		agents *chimeraDiscoveryAgentFake
	}{
		{name: "already tmux", agents: &chimeraDiscoveryAgentFake{session: &store.AgentSession{ID: 17, TaskID: "TASK-42", Status: "running"}}},
		{name: "binding changed", agents: &chimeraDiscoveryAgentFake{session: &store.AgentSession{ID: 17, TaskID: "TASK-42", Status: "running", ChimeraEndpoint: &endpoint, ChimeraSessionID: &sessionID}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := New(nil, tt.agents, nil, ":0")
			request := httptest.NewRequest(http.MethodPost, "/api/agents/TASK-42/chimera/downgrade", nil)
			response := httptest.NewRecorder()
			server.Handler().ServeHTTP(response, request)
			if response.Code != http.StatusConflict {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
		})
	}
}

func TestChimeraDiscoverEndpointRejectsInvalidTargetsAndDiscoveryFailures(t *testing.T) {
	t.Parallel()
	endpoint := "http://127.0.0.1:1234"
	tests := []struct {
		name       string
		agents     *chimeraDiscoveryAgentFake
		wantStatus int
	}{
		{name: "missing active agent", agents: &chimeraDiscoveryAgentFake{sessionErr: store.ErrNotFound}, wantStatus: http.StatusNotFound},
		{name: "non-Chimera agent", agents: &chimeraDiscoveryAgentFake{session: &store.AgentSession{AgentKind: "shell", Status: "running"}}, wantStatus: http.StatusConflict},
		{name: "inactive agent", agents: &chimeraDiscoveryAgentFake{session: &store.AgentSession{AgentKind: "chimera", Status: "dead"}}, wantStatus: http.StatusConflict},
		{name: "already native", agents: &chimeraDiscoveryAgentFake{session: &store.AgentSession{AgentKind: "chimera", Status: "running", ChimeraEndpoint: &endpoint}}, wantStatus: http.StatusConflict},
		{name: "no verified instance", agents: &chimeraDiscoveryAgentFake{session: &store.AgentSession{AgentKind: "chimera", Status: "running"}, discoverErr: service.ErrChimeraDiscoveryNotFound}, wantStatus: http.StatusNotFound},
		{name: "ambiguous instances", agents: &chimeraDiscoveryAgentFake{session: &store.AgentSession{AgentKind: "chimera", Status: "running"}, discoverErr: service.ErrChimeraDiscoveryAmbiguous}, wantStatus: http.StatusConflict},
		{name: "persistence failure", agents: &chimeraDiscoveryAgentFake{session: &store.AgentSession{AgentKind: "chimera", Status: "running"}, discoverErr: errors.New("database unavailable")}, wantStatus: http.StatusInternalServerError},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := New(nil, tt.agents, nil, ":0")
			request := httptest.NewRequest(http.MethodPost, "/api/agents/TASK-42/chimera/discover", nil)
			response := httptest.NewRecorder()
			server.Handler().ServeHTTP(response, request)
			if response.Code != tt.wantStatus {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
		})
	}
}

func TestNativeUpgradeEndpointRebindsAClaudeCodeAgent(t *testing.T) {
	t.Parallel()
	agents := &chimeraDiscoveryAgentFake{session: &store.AgentSession{TaskID: "TASK-42", AgentKind: "claude-code", Status: "running"}}
	server := New(nil, agents, nil, ":0")
	response := httptest.NewRecorder()

	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/agents/TASK-42/chimera/discover", nil))

	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if agents.discovered != "TASK-42" {
		t.Fatalf("discovered task = %q", agents.discovered)
	}
}

func TestNativeUpgradeEndpointExplainsAMissingClaudeCodeBridge(t *testing.T) {
	t.Parallel()
	agents := &chimeraDiscoveryAgentFake{
		session:     &store.AgentSession{TaskID: "TASK-42", AgentKind: "claude-code", Status: "running"},
		discoverErr: service.ErrChimeraDiscoveryNotFound,
	}
	server := New(nil, agents, nil, ":0")
	response := httptest.NewRecorder()

	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/agents/TASK-42/chimera/discover", nil))

	if response.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if body := response.Body.String(); !strings.Contains(body, "Claude Code") || strings.Contains(body, "Chimera") {
		t.Fatalf("body=%q, want it to speak of the Claude Code session, not Chimera", body)
	}
}

func TestNativeUpgradeEndpointRebindsACodexAgent(t *testing.T) {
	t.Parallel()
	agents := &chimeraDiscoveryAgentFake{session: &store.AgentSession{TaskID: "TASK-42", AgentKind: "codex", Status: "running"}}
	server := New(nil, agents, nil, ":0")
	response := httptest.NewRecorder()

	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/agents/TASK-42/chimera/discover", nil))

	if response.Code != http.StatusOK || agents.discovered != "TASK-42" {
		t.Fatalf("status=%d discovered=%q body=%s", response.Code, agents.discovered, response.Body.String())
	}
}

func TestNativeUpgradeEndpointExplainsAMissingCodexBridge(t *testing.T) {
	t.Parallel()
	agents := &chimeraDiscoveryAgentFake{
		session:     &store.AgentSession{TaskID: "TASK-42", AgentKind: "codex", Status: "running"},
		discoverErr: service.ErrChimeraDiscoveryNotFound,
	}
	server := New(nil, agents, nil, ":0")
	response := httptest.NewRecorder()

	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/agents/TASK-42/chimera/discover", nil))

	if response.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if body := response.Body.String(); !strings.Contains(body, "Codex") || strings.Contains(body, "Chimera") {
		t.Fatalf("body=%q, want it to speak of the Codex session, not Chimera", body)
	}
}

func TestNativeUpgradeEndpointRejectsAgentsWithNoNativeProtocol(t *testing.T) {
	t.Parallel()
	agents := &chimeraDiscoveryAgentFake{session: &store.AgentSession{TaskID: "TASK-42", AgentKind: "aider", Status: "running"}}
	server := New(nil, agents, nil, ":0")
	response := httptest.NewRecorder()

	server.Handler().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/agents/TASK-42/chimera/discover", nil))

	if response.Code != http.StatusConflict || agents.discovered != "" {
		t.Fatalf("status=%d discovered=%q", response.Code, agents.discovered)
	}
}
