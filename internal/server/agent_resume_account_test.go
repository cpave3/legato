package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// accountRestartFake is an agent service that can move an agent to
// another Claude account.
type accountRestartFake struct {
	restartAgentFake
	movedTo string
}

func (f *accountRestartFake) RestartAgentOnAccount(_ context.Context, taskID string, resources []service.Resource, account string) error {
	if f.err != nil {
		return f.err
	}
	f.restarted, f.resources, f.movedTo = taskID, resources, account
	return nil
}

func (f *accountRestartFake) ClaudeAccountChoices() []service.ClaudeAccountChoice {
	return []service.ClaudeAccountChoice{{Name: "spare", Label: "Spare subscription", Provider: "claude"}}
}

func TestRestartingOnAnotherAccountMovesTheAgent(t *testing.T) {
	t.Parallel()
	agents := &accountRestartFake{restartAgentFake: restartAgentFake{attached: []string{"Vault"}}}
	srv := restartServer(&agents.restartAgentFake)
	srv.agents = agents

	var answer struct {
		Restarted    bool   `json:"restarted"`
		Account      string `json:"account"`
		AccountLabel string `json:"account_label"`
	}
	status := serveJSON(t, srv, http.MethodPost, "/api/agents/T-1/restart", `{"account": "spare"}`, &answer)

	if status != http.StatusOK || agents.movedTo != "spare" || agents.restarted != "T-1" {
		t.Fatalf("status = %d, moved to %q", status, agents.movedTo)
	}
	if !answer.Restarted || answer.Account != "spare" || answer.AccountLabel != "Spare subscription" {
		t.Fatalf("answer = %+v", answer)
	}
	if len(agents.resources) != 1 || agents.resources[0].Name != "Vault" {
		t.Fatalf("resources = %+v, want Vault kept", agents.resources)
	}
}

func TestRestartingOnAnotherAccountRefusals(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		body string
		err  error
		want int
	}{
		"with the sandbox switched":  {body: `{"account": "spare", "switch_sandbox": true}`, want: http.StatusBadRequest},
		"with the host network set":  {body: `{"account": "spare", "docker_host_network": true}`, want: http.StatusBadRequest},
		"to an account not set up":   {body: `{"account": "nowhere"}`, err: fmt.Errorf("%w: Claude account \"nowhere\" is not configured", service.ErrUnknownClaudeAccount), want: http.StatusBadRequest},
		"of an agent that cannot be": {body: `{"account": "spare"}`, err: fmt.Errorf("%w: only a Claude Code conversation can move", service.ErrAgentNotRestartable), want: http.StatusConflict},
		"that the resume refuses":    {body: `{"account": "spare"}`, err: fmt.Errorf("%w: already on spare", service.ErrTaskResumeConflict), want: http.StatusConflict},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			agents := &accountRestartFake{restartAgentFake: restartAgentFake{err: c.err}}
			srv := restartServer(&agents.restartAgentFake)
			srv.agents = agents
			var failure struct{ Error string }
			if status := serveJSON(t, srv, http.MethodPost, "/api/agents/T-1/restart", c.body, &failure); status != c.want || failure.Error == "" {
				t.Fatalf("status = %d, body %+v; want %d with the reason", status, failure, c.want)
			}
		})
	}
}

type interruptedAccountFake struct {
	interruptedFake
	movedTo string
}

func (f *interruptedAccountFake) ResumeInterruptedAgentOnAccount(_ context.Context, taskID, account string) error {
	if f.err != nil {
		return f.err
	}
	f.resumed, f.movedTo = taskID, account
	return nil
}

func TestResumingAnInterruptedAgentOnAnotherAccount(t *testing.T) {
	t.Parallel()
	agents := &interruptedAccountFake{}
	srv := New(nil, agents, nil, ":0")

	work := "work"
	agents.list = []service.InterruptedAgent{{TaskID: "T-1", AgentKind: "claude-code", Resumable: true, Account: &work}, {TaskID: "T-2", AgentKind: "codex"}}
	var listed struct {
		Agents []map[string]any `json:"agents"`
	}
	serveJSON(t, srv, http.MethodGet, "/api/agents/interrupted", "", &listed)
	if len(listed.Agents) != 2 || listed.Agents[0]["account"] != "work" {
		t.Fatalf("listed = %+v, want T-1 on account work", listed.Agents)
	}
	if _, ok := listed.Agents[1]["account"]; ok {
		t.Fatalf("a Codex agent was listed with an account: %+v", listed.Agents[1])
	}

	if status := serveJSON(t, srv, http.MethodPost, "/api/agents/T-1/resume", `{"account": "spare"}`, nil); status != http.StatusOK || agents.movedTo != "spare" || agents.resumed != "T-1" {
		t.Fatalf("status = %d, resumed %q on %q", status, agents.resumed, agents.movedTo)
	}
	var failure struct{ Error string }
	if status := serveJSON(t, srv, http.MethodPost, "/api/agents/T-2/resume", `{"account": "spare", "fresh": true}`, &failure); status != http.StatusBadRequest || failure.Error == "" {
		t.Fatalf("fresh with an account: status = %d, %+v", status, failure)
	}
	agents.err = fmt.Errorf("%w: unknown", service.ErrUnknownClaudeAccount)
	if status := serveJSON(t, srv, http.MethodPost, "/api/agents/T-1/resume", `{"account": "nowhere"}`, nil); status != http.StatusBadRequest {
		t.Fatalf("unknown account: status = %d", status)
	}
}

type accountHistoryFake struct {
	SessionHistory
	target, account string
	err             error
}

func (f *accountHistoryFake) RestoreOnAccount(_ context.Context, id int64, target, account string) (string, error) {
	f.target, f.account = target, account
	return "T-1", f.err
}

func TestRestoringASessionOnAnotherAccount(t *testing.T) {
	t.Parallel()
	history := &accountHistoryFake{}
	srv := New(nil, nil, nil, ":0")
	srv.SetSessionHistory(history)

	if status := serveJSON(t, srv, http.MethodPost, "/api/sessions/7/restore", `{"target": "task", "account": "spare"}`, nil); status != http.StatusOK || history.account != "spare" || history.target != "task" {
		t.Fatalf("status = %d, restored into %q on %q", status, history.target, history.account)
	}
	var failure struct{ Error string }
	if status := serveJSON(t, srv, http.MethodPost, "/api/sessions/7/restore", `{"target": "task", "account": "spare", "fresh": true}`, &failure); status != http.StatusBadRequest || failure.Error == "" {
		t.Fatalf("fresh with an account: status = %d, %+v", status, failure)
	}
	history.err = fmt.Errorf("%w: unknown", service.ErrUnknownClaudeAccount)
	if status := serveJSON(t, srv, http.MethodPost, "/api/sessions/7/restore", `{"target": "task", "account": "nowhere"}`, nil); status != http.StatusBadRequest {
		t.Fatalf("unknown account: status = %d", status)
	}
}

func claudeSaved(account string) map[string]*service.TaskResumeSession {
	return map[string]*service.TaskResumeSession{"claude-code": {ID: "conversation-1", CWD: "/src", StorageDir: "/home/me/.claude-" + account, AccountIdentity: &store.AgentAccountIdentity{Provider: "claude", Account: account}}}
}

func TestTaskAgentResumesOnAnotherAccountOnlyWhenAskedToResume(t *testing.T) {
	t.Parallel()
	board := &mockBoardService{cardDetail: &service.CardDetail{ID: "T-1"}}

	agents := &taskAgentFake{defaultAdapter: "claude-code", nativeSessions: claudeSaved("work")}
	rec := serve(New(board, agents, nil, ":0"), http.MethodPost, "/api/tasks/T-1/agent", `{"agent_kind":"claude-code","account":"spare","session_policy":"resume"}`)
	if rec.Code != http.StatusCreated || agents.opts.ResumeAccount != "spare" || agents.opts.Account != "" || agents.opts.SessionPolicy != "resume" {
		t.Fatalf("explicit resume on spare: %d %s, options %+v", rec.Code, rec.Body, agents.opts)
	}

	// The account it is on already: a plain resume.
	agents = &taskAgentFake{defaultAdapter: "claude-code", nativeSessions: claudeSaved("work")}
	rec = serve(New(board, agents, nil, ":0"), http.MethodPost, "/api/tasks/T-1/agent", `{"agent_kind":"claude-code","account":"work","session_policy":"resume"}`)
	if rec.Code != http.StatusCreated || agents.opts.ResumeAccount != "" {
		t.Fatalf("resume on its own account: %d, options %+v", rec.Code, agents.opts)
	}
	// The saved conversation goes by its storage as well as its ID: after a
	// move, its ID is in both accounts' history.
	if agents.opts.ResumeSessionID != "conversation-1" || agents.opts.ResumeStorageDir != "/home/me/.claude-work" {
		t.Fatalf("resume selector = %q in %q", agents.opts.ResumeSessionID, agents.opts.ResumeStorageDir)
	}

	// No session_policy: an account picker's value never moves a conversation.
	agents = &taskAgentFake{defaultAdapter: "claude-code", nativeSessions: claudeSaved("work")}
	rec = serve(New(board, agents, nil, ":0"), http.MethodPost, "/api/tasks/T-1/agent", `{"agent_kind":"claude-code","account":"spare"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `session_policy`) || agents.spawned != "" {
		t.Fatalf("implicit resume on another account: %d %s", rec.Code, rec.Body)
	}

	// A running agent is moved by restarting it.
	agents = &taskAgentFake{live: true, defaultAdapter: "claude-code", nativeSessions: claudeSaved("work")}
	rec = serve(New(board, agents, nil, ":0"), http.MethodPost, "/api/tasks/T-1/agent", `{"agent_kind":"claude-code","account":"spare","session_policy":"resume"}`)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "/restart") {
		t.Fatalf("running agent: %d %s", rec.Code, rec.Body)
	}
}
