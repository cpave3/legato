package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

type modelCapAgents struct {
	spawnRecordingAgents
	caps          map[string]service.AdapterModelCapabilities
	lastCapDir    string
	refreshed     bool
	validateErr   error
	validatedOpts []service.AgentSpawnOptions
}

func (m *modelCapAgents) AdapterModelCapabilities(_ context.Context, workingDir string) map[string]service.AdapterModelCapabilities {
	m.lastCapDir = workingDir
	return m.caps
}

func (m *modelCapAgents) RefreshAdapterModelCapabilities(_ context.Context, workingDir string) map[string]service.AdapterModelCapabilities {
	m.lastCapDir = workingDir
	m.refreshed = true
	return m.caps
}

func (m *modelCapAgents) ValidateLaunchModel(_ context.Context, _ string, opt service.AgentSpawnOptions) error {
	m.validatedOpts = append(m.validatedOpts, opt)
	return m.validateErr
}

type taskModelAgents struct {
	reportingAgents
	running     bool
	validateErr error
	spawnErr    error
}

func (t *taskModelAgents) CaptureOutput(context.Context, string) (string, error) {
	if t.running {
		return "running output", nil
	}
	return "", fmt.Errorf("not running")
}

func (t *taskModelAgents) ValidateLaunchModel(context.Context, string, service.AgentSpawnOptions) error {
	return t.validateErr
}

func (t *taskModelAgents) SpawnAgent(ctx context.Context, taskID string, w, h int, opts ...service.AgentSpawnOptions) error {
	if len(opts) > 0 {
		t.opts = opts[0]
	}
	if t.spawnErr != nil {
		return t.spawnErr
	}
	return t.reportingAgents.SpawnAgent(ctx, taskID, w, h, opts...)
}

func TestAdaptersEndpointIncludesModelCapabilities(t *testing.T) {
	t.Parallel()
	agents := &modelCapAgents{
		caps: map[string]service.AdapterModelCapabilities{
			"chimera": {
				Adapter:             "chimera",
				SupportsSelection:   true,
				SupportsEnumeration: true,
				AllowsCustom:        true,
				ProviderQualified:   true,
				DefaultModel:        "local/My Model",
				Models:              []service.LaunchModelOption{{ID: "local/My Model", Provider: "local", IsDefault: true}},
			},
			"shell": {Adapter: "shell", SupportsSelection: false, Models: []service.LaunchModelOption{}, Note: "Shell sessions do not use a model."},
		},
	}
	srv := New(&mockBoardService{}, agents, nil, ":0")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/adapters?working_dir=/tmp/work", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if agents.lastCapDir != "/tmp/work" {
		t.Errorf("lastCapDir = %q, want /tmp/work", agents.lastCapDir)
	}
	var body struct {
		Models map[string]service.AdapterModelCapabilities `json:"models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Models["chimera"].DefaultModel != "local/My Model" || body.Models["shell"].SupportsSelection {
		t.Fatalf("models = %+v", body.Models)
	}

	// ?refresh=1 invokes synchronous revalidation.
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/adapters?working_dir=/tmp/work&refresh=1", nil))
	if rec.Code != http.StatusOK || !agents.refreshed {
		t.Fatalf("refresh status=%d refreshed=%v", rec.Code, agents.refreshed)
	}
}

func TestSpawnAgentEndpointAcceptsModelAndRejectsUnknownFieldsOrInvalidModel(t *testing.T) {
	t.Parallel()
	agents := &modelCapAgents{}
	srv, _ := directoryServer(t, agents)

	// Accepts provider-qualified model with spaces.
	code := serveJSON(t, srv, http.MethodPost, "/api/agents/spawn", `{"title":"Spaced","agent_kind":"chimera","model":"local/My Model With Spaces","prompt":"hi"}`, nil)
	if code != http.StatusCreated {
		t.Fatalf("status = %d, want 201", code)
	}
	if len(agents.spawned) != 1 || agents.spawned[0].Model != "local/My Model With Spaces" {
		t.Fatalf("spawned = %+v", agents.spawned)
	}

	// Rejects unknown fields instead of silently dropping them.
	code = serveJSON(t, srv, http.MethodPost, "/api/agents/spawn", `{"title":"Typo","modle":"gpt-5"}`, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("unknown field status = %d, want 400", code)
	}

	// Rejects invalid model synchronously even for background repo clone spawns.
	agents.validateErr = fmt.Errorf("%w: ghost provider not configured", service.ErrInvalidModel)
	code = serveJSON(t, srv, http.MethodPost, "/api/agents/spawn", `{"title":"Repo","agent_kind":"chimera","model":"ghost/x","repo":"cpave3/legato"}`, nil)
	if code != http.StatusBadRequest {
		t.Fatalf("invalid model on repo spawn status = %d, want 400", code)
	}

	// Rejects model conflict with 409.
	agents.validateErr = fmt.Errorf("%w: choose either a model or a tier", service.ErrModelConflict)
	code = serveJSON(t, srv, http.MethodPost, "/api/agents/spawn", `{"title":"Conflict","agent_kind":"chimera","model":"local/x","tier":"small"}`, nil)
	if code != http.StatusConflict {
		t.Fatalf("model conflict status = %d, want 409", code)
	}
}

func TestTaskAgentEndpointHandlesModelAndRefusesRunningModelChange(t *testing.T) {
	t.Parallel()
	taskAgents := &taskModelAgents{}
	srv := New(&mockBoardService{cardDetail: &service.CardDetail{ID: "T-1"}}, taskAgents, nil, ":0")

	// Passes explicit model through.
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/tasks/T-1/agent", strings.NewReader(`{"agent_kind":"chimera","model":"local/My Model","prompt":"go"}`)))
	if rec.Code != http.StatusCreated || taskAgents.opts.Model != "local/My Model" {
		t.Fatalf("status=%d model=%q body=%s", rec.Code, taskAgents.opts.Model, rec.Body.String())
	}

	// Refuses model change when task already has a running agent.
	taskAgents.running = true
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/tasks/T-1/agent", strings.NewReader(`{"agent_kind":"chimera","model":"local/Other","prompt":"go"}`)))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "local/Other") {
		t.Fatalf("running model refusal status=%d body=%q", rec.Code, rec.Body.String())
	}

	// Refuses invalid model with 400.
	taskAgents.running = false
	taskAgents.validateErr = fmt.Errorf("%w: unknown provider", service.ErrInvalidModel)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/tasks/T-1/agent", strings.NewReader(`{"agent_kind":"chimera","model":"ghost/x"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid model status=%d body=%q", rec.Code, rec.Body.String())
	}
}

func TestHandoffEndpointCarriesLaunchModel(t *testing.T) {
	t.Parallel()
	srv := New(&mockBoardService{cardDetail: &service.CardDetail{ID: "T-1"}}, nil, nil, ":0")
	handoff := &accountHandoffHTTP{}
	srv.SetMainHandoffs(handoff)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/tasks/T-1/handoff", strings.NewReader(`{"worker":"w-1","purpose":"make-change","repo":"acme/widget","agent_kind":"claude-code","model":"claude-opus-4-7"}`)))
	if rec.Code != http.StatusCreated || handoff.got.Model != "claude-opus-4-7" {
		t.Fatalf("handoff model lost: status=%d body=%s req=%+v", rec.Code, rec.Body.String(), handoff.got)
	}
}
