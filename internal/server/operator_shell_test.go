package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

// fakeShells is the operator's shells as the routes see them.
type fakeShells struct {
	open    map[string]service.OperatorShell
	opened  []string
	closed  []string
	openErr error
}

func (f *fakeShells) Open(_ context.Context, agentID string, cols, rows int) (service.OperatorShell, bool, error) {
	f.opened = append(f.opened, agentID)
	if f.openErr != nil {
		return service.OperatorShell{}, false, f.openErr
	}
	taskID, _ := service.SplitAgentID(agentID)
	if shell, ok := f.open[taskID]; ok {
		return shell, true, nil
	}
	shell := service.OperatorShell{AgentID: taskID + "_shell", TaskID: taskID, Title: "Fix it", TmuxSession: "legato-" + taskID + "_shell", WorkingDir: "/jobs/ex-1/repo"}
	if f.open == nil {
		f.open = map[string]service.OperatorShell{}
	}
	f.open[taskID] = shell
	return shell, false, nil
}

func (f *fakeShells) Close(_ context.Context, agentID string) error {
	taskID, _ := service.SplitAgentID(agentID)
	if _, ok := f.open[taskID]; !ok {
		return service.ErrShellNotOpen
	}
	delete(f.open, taskID)
	f.closed = append(f.closed, agentID)
	return nil
}

func (f *fakeShells) List(context.Context) ([]service.OperatorShell, error) {
	var out []service.OperatorShell
	for _, shell := range f.open {
		out = append(out, shell)
	}
	return out, nil
}

func shellRequest(t *testing.T, srv *Server, method, agentID, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "/api/agents/"+agentID+"/shell", strings.NewReader(body))
	req.SetPathValue("task_id", agentID)
	rec := httptest.NewRecorder()
	srv.operatorShellHandler().ServeHTTP(rec, req)
	return rec
}

func TestOpenShellRouteOpensTheCardsShellAndAgainGoesToIt(t *testing.T) {
	t.Parallel()
	shells := &fakeShells{}
	srv := New(nil, &twoSlotAgents{}, nil, "")
	srv.SetOperatorShells(shells)

	rec := shellRequest(t, srv, http.MethodPost, "T-1_reviewer", `{"cols":120,"rows":40}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var got struct {
		AgentID    string `json:"agent_id"`
		TaskID     string `json:"task_id"`
		WorkingDir string `json:"working_dir"`
		Existing   bool   `json:"existing"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.AgentID != "T-1_shell" || got.TaskID != "T-1" || got.WorkingDir != "/jobs/ex-1/repo" || got.Existing {
		t.Fatalf("answer = %+v", got)
	}
	rec = shellRequest(t, srv, http.MethodPost, "T-1", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || !got.Existing || got.AgentID != "T-1_shell" {
		t.Fatalf("second open = %s", rec.Body.String())
	}
}

func TestOpenShellRouteSaysWhyItCannot(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		err  error
		code int
	}{
		{service.ErrShellNoFolder, http.StatusConflict},
		{service.ErrShellNoAgent, http.StatusNotFound},
	} {
		srv := New(nil, &twoSlotAgents{}, nil, "")
		srv.SetOperatorShells(&fakeShells{openErr: tc.err})
		rec := shellRequest(t, srv, http.MethodPost, "T-1", "")
		if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.err.Error()) {
			t.Errorf("%v: status %d, body %s", tc.err, rec.Code, rec.Body.String())
		}
	}
}

func TestCloseShellRouteEndsTheShell(t *testing.T) {
	t.Parallel()
	shells := &fakeShells{}
	srv := New(nil, &twoSlotAgents{}, nil, "")
	srv.SetOperatorShells(shells)
	shellRequest(t, srv, http.MethodPost, "T-1", "")

	if rec := shellRequest(t, srv, http.MethodDelete, "T-1_shell", ""); rec.Code != http.StatusOK {
		t.Fatalf("close: %d %s", rec.Code, rec.Body.String())
	}
	if rec := shellRequest(t, srv, http.MethodDelete, "T-1_shell", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("closing a closed shell: %d", rec.Code)
	}
}

func TestKillRouteClosesAShell(t *testing.T) {
	t.Parallel()
	shells := &fakeShells{}
	agents := &slotAgentService{}
	srv := New(nil, agents, nil, "")
	srv.SetOperatorShells(shells)
	shellRequest(t, srv, http.MethodPost, "T-1", "")

	req := httptest.NewRequest(http.MethodPost, "/api/agents/kill", strings.NewReader(`{"task_id":"T-1","slot":"shell"}`))
	rec := httptest.NewRecorder()
	srv.killAgentHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || len(shells.closed) != 1 || agents.killedSlot != "" {
		t.Fatalf("status %d, closed %v, agent killed in slot %q", rec.Code, shells.closed, agents.killedSlot)
	}
}

func TestAgentListsShowTheShellBesideItsCardsAgents(t *testing.T) {
	t.Parallel()
	shells := &fakeShells{}
	srv := New(nil, &twoSlotAgents{}, nil, "")
	srv.SetOperatorShells(shells)
	shellRequest(t, srv, http.MethodPost, "T-1", "")

	req := httptest.NewRequest(http.MethodGet, "/api/agents?shells=1", nil)
	rec := httptest.NewRecorder()
	srv.agentsHandler().ServeHTTP(rec, req)
	var agents []AgentResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &agents); err != nil {
		t.Fatal(err)
	}
	var shell *AgentResponse
	for i := range agents {
		if agents[i].TaskID == "T-1_shell" {
			shell = &agents[i]
		}
	}
	if len(agents) != 3 || shell == nil {
		t.Fatalf("agents = %+v, want the two agents and the shell", agents)
	}
	if shell.CardTaskID != "T-1" || shell.Slot != "shell" || shell.AgentKind != "shell" || shell.Status != "running" ||
		shell.WorkingDir != "/jobs/ex-1/repo" || shell.Glance != "" || shell.Activity != "" || shell.TmuxSession != "legato-T-1_shell" {
		t.Fatalf("shell row = %+v", *shell)
	}

	// Every other list is of agents only: the Stream Deck, the palette and
	// the glasses read the plain list and count what is in it.
	for _, path := range []string{"/api/agents", "/api/agents?task=T-1", "/api/agents?shells=1&status=running", "/api/agents?view=compact"} {
		rec = httptest.NewRecorder()
		srv.agentsHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if strings.Contains(rec.Body.String(), "T-1_shell") {
			t.Fatalf("%s has the shell: %s", path, rec.Body.String())
		}
	}
}

func TestTheReeveCannotOpenOrCloseAShell(t *testing.T) {
	t.Parallel()
	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		if info := ClassifyRequest(httptest.NewRequest(method, "/api/agents/T-1/shell", nil)); info.Class != ClassNever || !info.Known {
			t.Errorf("%s shell route = %+v, want never", method, info)
		}
	}
}
