package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

type taskAgentFake struct {
	service.AgentService
	live             bool
	defaultAdapter   string
	chimeraSessionID string
	nativeSessions   map[string]*service.TaskResumeSession
	spawnErr         error
	spawned          string
	opts             service.AgentSpawnOptions
	// taskDefaults, when set, is the agent new work on the task gets: its
	// repository's default, which may differ from defaultAdapter.
	taskDefaults string
}

func (f *taskAgentFake) CaptureOutput(context.Context, string) (string, error) {
	if f.live {
		return "running", nil
	}
	return "", errors.New("not running")
}
func (f *taskAgentFake) SpawnAgent(_ context.Context, taskID string, _ int, _ int, options ...service.AgentSpawnOptions) error {
	f.spawned = taskID
	if len(options) > 0 {
		f.opts = options[0]
	}
	return f.spawnErr
}
func (f *taskAgentFake) GetTaskResumeSession(_ context.Context, _ string, kind string) (*service.TaskResumeSession, error) {
	if kind == "" {
		kind = f.defaultAdapter
	}
	if saved := f.nativeSessions[kind]; saved != nil {
		copy := *saved
		copy.AgentKind = kind
		return &copy, nil
	}
	if kind == "chimera" && f.chimeraSessionID != "" {
		return &service.TaskResumeSession{AgentKind: "chimera", ID: f.chimeraSessionID}, nil
	}
	return nil, nil
}
func (f *taskAgentFake) DefaultAdapter() string { return f.defaultAdapter }
func (f *taskAgentFake) NewWorkDefaultsFor(context.Context, string, service.AgentSpawnOptions) (service.NewWorkDefaults, error) {
	if f.taskDefaults != "" {
		return service.NewWorkDefaults{Agent: f.taskDefaults}, nil
	}
	return service.NewWorkDefaults{Agent: f.defaultAdapter}, nil
}

// A fresh session is checked against the task's repository default, which
// is the tool the spawn will start, not the global default.
func TestTaskAgentSessionPolicyFollowsTheTasksRepositoryDefault(t *testing.T) {
	t.Parallel()
	agents := &taskAgentFake{defaultAdapter: "shell", taskDefaults: "claude-code"}
	board := &mockBoardService{cardDetail: &service.CardDetail{ID: "T-1"}}
	server := New(board, agents, nil, ":0")
	request := httptest.NewRequest(http.MethodPost, "/api/tasks/T-1/agent", strings.NewReader(`{"session_policy":"new"}`))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK && response.Code != http.StatusCreated {
		t.Fatalf("status = %d body = %s", response.Code, response.Body.String())
	}
	if agents.spawned != "T-1" || !agents.opts.WorkingDirDefaulted {
		t.Fatalf("spawned %q opts %+v", agents.spawned, agents.opts)
	}
}

func TestTaskAgentEndpointCreatesTaskBoundAgent(t *testing.T) {
	t.Parallel()
	agents := &taskAgentFake{}
	board := &mockBoardService{cardDetail: &service.CardDetail{ID: "T-1"}}
	server := New(board, agents, nil, ":0")
	server.workDir = "/default"
	request := httptest.NewRequest(http.MethodPost, "/api/tasks/T-1/agent", strings.NewReader(`{"agent_kind":"chimera","working_dir":"/repo"}`))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if agents.spawned != "T-1" || agents.opts.AgentKind != "chimera" || agents.opts.WorkingDir != "/repo" {
		t.Fatalf("spawned=%q opts=%+v", agents.spawned, agents.opts)
	}
	if agents.opts.SessionPolicy != "" {
		t.Fatalf("new Chimera agent received resume policy: %+v", agents.opts)
	}
}

func TestTaskAgentEndpointResumesPersistedDefaultChimeraSession(t *testing.T) {
	t.Parallel()
	agents := &taskAgentFake{defaultAdapter: "chimera", chimeraSessionID: "persisted-session"}
	board := &mockBoardService{cardDetail: &service.CardDetail{ID: "T-1"}}
	server := New(board, agents, nil, ":0")
	request := httptest.NewRequest(http.MethodPost, "/api/tasks/T-1/agent", strings.NewReader(`{"working_dir":"/repo"}`))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if agents.opts.SessionPolicy != "resume" {
		t.Fatalf("resume options=%+v", agents.opts)
	}
	if agents.opts.ResumeSessionID != "persisted-session" {
		t.Fatalf("ResumeSessionID = %q, want persisted-session", agents.opts.ResumeSessionID)
	}
}

func TestTaskAgentEndpointResumesPersistedChimeraSession(t *testing.T) {
	t.Parallel()
	agents := &taskAgentFake{chimeraSessionID: "persisted-session"}
	board := &mockBoardService{cardDetail: &service.CardDetail{ID: "T-1"}}
	server := New(board, agents, nil, ":0")
	request := httptest.NewRequest(http.MethodPost, "/api/tasks/T-1/agent", strings.NewReader(`{"agent_kind":"chimera","working_dir":"/repo"}`))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if agents.opts.SessionPolicy != "resume" {
		t.Fatalf("resume options=%+v", agents.opts)
	}
	if agents.opts.ResumeSessionID != "persisted-session" {
		t.Fatalf("ResumeSessionID = %q, want persisted-session", agents.opts.ResumeSessionID)
	}
}

func TestTaskAgentEndpointExplicitlyResumesPersistedChimeraSession(t *testing.T) {
	t.Parallel()
	agents := &taskAgentFake{chimeraSessionID: "persisted-session"}
	board := &mockBoardService{cardDetail: &service.CardDetail{ID: "T-1"}}
	server := New(board, agents, nil, ":0")
	request := httptest.NewRequest(http.MethodPost, "/api/tasks/T-1/agent", strings.NewReader(`{"agent_kind":"chimera","session_policy":"resume"}`))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if agents.opts.SessionPolicy != "resume" {
		t.Fatalf("resume options=%+v", agents.opts)
	}
}

func TestTaskAgentEndpointStartsNewPersistedChimeraSession(t *testing.T) {
	t.Parallel()
	agents := &taskAgentFake{chimeraSessionID: "persisted-session"}
	board := &mockBoardService{cardDetail: &service.CardDetail{ID: "T-1"}}
	server := New(board, agents, nil, ":0")
	request := httptest.NewRequest(http.MethodPost, "/api/tasks/T-1/agent", strings.NewReader(`{"agent_kind":"chimera","session_policy":"new"}`))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if agents.opts.SessionPolicy != "new" {
		t.Fatalf("new session options=%+v", agents.opts)
	}
}

func TestTaskAgentEndpointRejectsStaleChimeraSessionChoice(t *testing.T) {
	t.Parallel()
	for _, policy := range []string{"resume", "new"} {
		t.Run(policy, func(t *testing.T) {
			agents := &taskAgentFake{}
			board := &mockBoardService{cardDetail: &service.CardDetail{ID: "T-1"}}
			server := New(board, agents, nil, ":0")
			request := httptest.NewRequest(http.MethodPost, "/api/tasks/T-1/agent", strings.NewReader(`{"agent_kind":"chimera","session_policy":"`+policy+`"}`))
			response := httptest.NewRecorder()
			server.Handler().ServeHTTP(response, request)
			if response.Code != http.StatusConflict {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
			if agents.spawned != "" {
				t.Fatalf("spawned=%q", agents.spawned)
			}
		})
	}
}

func TestTaskAgentEndpointRejectsInvalidChimeraSessionPolicy(t *testing.T) {
	t.Parallel()
	agents := &taskAgentFake{chimeraSessionID: "persisted-session"}
	board := &mockBoardService{cardDetail: &service.CardDetail{ID: "T-1"}}
	server := New(board, agents, nil, ":0")
	request := httptest.NewRequest(http.MethodPost, "/api/tasks/T-1/agent", strings.NewReader(`{"agent_kind":"chimera","session_policy":"replace"}`))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if agents.spawned != "" {
		t.Fatalf("spawned=%q", agents.spawned)
	}
}

func TestTaskAgentEndpointRejectsChimeraSessionPolicyForOtherAdapter(t *testing.T) {
	t.Parallel()
	agents := &taskAgentFake{defaultAdapter: "claude"}
	board := &mockBoardService{cardDetail: &service.CardDetail{ID: "T-1"}}
	server := New(board, agents, nil, ":0")
	request := httptest.NewRequest(http.MethodPost, "/api/tasks/T-1/agent", strings.NewReader(`{"agent_kind":"claude","session_policy":"resume"}`))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if agents.spawned != "" {
		t.Fatalf("spawned=%q", agents.spawned)
	}
}

func TestTaskAgentEndpointResumesLiveAgentWithoutSpawning(t *testing.T) {
	t.Parallel()
	agents := &taskAgentFake{live: true}
	board := &mockBoardService{cardDetail: &service.CardDetail{ID: "T-1"}}
	server := New(board, agents, nil, ":0")
	request := httptest.NewRequest(http.MethodPost, "/api/tasks/T-1/agent", strings.NewReader(`{"session_policy":"invalid"}`))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if agents.spawned != "" {
		t.Fatalf("spawned=%q", agents.spawned)
	}
}

func TestTaskAgentEndpointExpandsAWorkingDirectoryThatStartsWithATilde(t *testing.T) {
	t.Parallel()
	agents := &taskAgentFake{}
	board := &mockBoardService{cardDetail: &service.CardDetail{ID: "T-1"}}
	server := New(board, agents, nil, ":0")
	server.SetDirectoryService(service.NewDirectoryService(nil, nil, "/home/me"))
	request := httptest.NewRequest(http.MethodPost, "/api/tasks/T-1/agent", strings.NewReader(`{"working_dir":"~/Projects/legato/"}`))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if agents.opts.WorkingDir != "/home/me/Projects/legato" {
		t.Fatalf("WorkingDir = %q", agents.opts.WorkingDir)
	}
}
