package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/engine/transcript"
)

// accountMoveFixture is a Claude Code agent on account "work", with a
// second account "spare" configured, whose conversation-1 has a transcript,
// a sub-agent and a tool result under work's folder.
type accountMoveFixture struct {
	restartFixture
	svc      *agentService
	work     config.ClaudeAccount
	spare    config.ClaudeAccount
	cwd      string
	taskID   string
	relative string // the transcript's path under an account's folder
}

func newAccountMoveFixture(t *testing.T) accountMoveFixture {
	t.Helper()
	f := newRestartFixture(t)
	for _, key := range namedAccountAuthVars {
		t.Setenv(key, "")
	}
	svc := f.svc.(*agentService)
	m := accountMoveFixture{restartFixture: f, svc: svc, cwd: t.TempDir(), taskID: "task-m"}
	for _, name := range []string{"work", "spare"} {
		root := t.TempDir()
		data := fmt.Sprintf(`{"claudeAiOauth":{"accessToken":"synthetic-only","expiresAt":%d}}`, time.Now().Add(time.Hour).UnixMilli())
		if err := os.WriteFile(filepath.Join(root, ".credentials.json"), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		account := config.ClaudeAccount{Name: name, Label: strings.ToUpper(name[:1]) + name[1:], ConfigDir: root}
		svc.claudeAccounts = append(svc.claudeAccounts, account)
		if name == "work" {
			m.work = account
		} else {
			m.spare = account
		}
	}
	m.relative = filepath.Join("projects", transcript.ClaudeProjectFolder(m.cwd), "conversation-1.jsonl")
	createTask(t, f.store, m.taskID)
	if err := svc.SpawnAgent(context.Background(), m.taskID, 0, 0, AgentSpawnOptions{AgentKind: "claude-code", Account: "work", WorkingDir: m.cwd, Unsandboxed: true}); err != nil {
		t.Fatal(err)
	}
	m.writeConversation(t, m.work.ConfigDir, "{\"type\":\"user\"}\n")
	f.reportAs(t, m.taskID, m.cwd, "conversation-1")
	return m
}

// writeConversation writes conversation-1 under an account's folder.
func (m accountMoveFixture) writeConversation(t *testing.T, root, body string) {
	t.Helper()
	files := map[string]string{
		filepath.Join(root, m.relative): body,
		filepath.Join(root, strings.TrimSuffix(m.relative, ".jsonl"), "subagents", "agent-1.jsonl"): "{}\n",
		filepath.Join(root, strings.TrimSuffix(m.relative, ".jsonl"), "tool-results", "out.txt"):    "output",
	}
	for path, data := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func (m accountMoveFixture) read(t *testing.T, root string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, m.relative))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// account is the account the task's newest execution runs on.
func (m accountMoveFixture) account(t *testing.T) *store.AgentAccountIdentity {
	t.Helper()
	session, err := m.store.GetAgentSessionByTaskID(context.Background(), m.taskID)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := m.store.ExecutionAccount(context.Background(), session.ExecutionID)
	if err != nil || identity == nil {
		t.Fatalf("no account on %s: %v", session.ExecutionID, err)
	}
	return identity
}

// launchedOn waits for the launch of conversation-1 on an account's folder.
func (m accountMoveFixture) launchedOn(t *testing.T, root string) {
	t.Helper()
	want := "CLAUDE_CONFIG_DIR=" + shellWord(root) + " claude --resume conversation-1"
	deadline := time.Now().Add(2 * time.Second)
	for {
		lines := m.tmux.sentLinesFor("legato-" + m.taskID)
		for _, line := range lines {
			if strings.Contains(line, want) {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("lines = %q, want one that has %q", lines, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (m accountMoveFixture) restartOn(account string) error {
	return m.svc.RestartAgentOnAccount(context.Background(), m.taskID, nil, account)
}

// stillRunsOnWork checks a refused move left the agent as it was.
func (m accountMoveFixture) stillRunsOnWork(t *testing.T, launches int) {
	t.Helper()
	if !m.tmux.sessionAlive("legato-" + m.taskID) {
		t.Fatal("the agent was stopped")
	}
	if got := len(m.tmux.sentLinesFor("legato-" + m.taskID)); got != launches {
		t.Fatalf("lines sent = %d, want %d: something was started", got, launches)
	}
	if got := m.account(t); got.Account != "work" {
		t.Fatalf("account = %+v, want work", got)
	}
	if _, err := os.Stat(filepath.Join(m.spare.ConfigDir, m.relative)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the conversation was copied: %v", err)
	}
}

func TestRestartOnAccountResumesACopyOfTheConversationOnTheOtherAccount(t *testing.T) {
	m := newAccountMoveFixture(t)

	if err := m.restartOn("spare"); err != nil {
		t.Fatal(err)
	}

	m.launchedOn(t, m.spare.ConfigDir)
	note := sentLineEventually(t, m.tmux, m.taskID, "[legato account] ")
	for _, want := range []string{"Work", "Spare", m.work.ConfigDir, m.spare.ConfigDir} {
		if !strings.Contains(note, want) {
			t.Errorf("note %q does not name %q", note, want)
		}
	}
	if got := m.account(t); got.Account != "spare" || got.ConfigDir != m.spare.ConfigDir {
		t.Fatalf("account = %+v, want spare", got)
	}
	if got := m.read(t, m.spare.ConfigDir); got != "{\"type\":\"user\"}\n" {
		t.Fatalf("copied transcript = %q", got)
	}
	for _, rel := range []string{"subagents/agent-1.jsonl", "tool-results/out.txt"} {
		if _, err := os.Stat(filepath.Join(m.spare.ConfigDir, strings.TrimSuffix(m.relative, ".jsonl"), rel)); err != nil {
			t.Errorf("%s not copied: %v", rel, err)
		}
	}
	if got := m.read(t, m.work.ConfigDir); got != "{\"type\":\"user\"}\n" {
		t.Fatalf("original transcript = %q, want it kept", got)
	}
}

// The conversation is copied once the agent has stopped writing it.
func TestRestartOnAccountCopiesAfterTheStop(t *testing.T) {
	m := newAccountMoveFixture(t)
	m.tmux.onKill = func(string) {
		m.writeConversation(t, m.work.ConfigDir, "{\"type\":\"user\"}\n{\"type\":\"assistant\"}\n")
	}

	if err := m.restartOn("spare"); err != nil {
		t.Fatal(err)
	}

	if got := m.read(t, m.spare.ConfigDir); got != "{\"type\":\"user\"}\n{\"type\":\"assistant\"}\n" {
		t.Fatalf("copied transcript = %q, want what the agent wrote before it stopped", got)
	}
}

func TestRestartOnAccountRefusesBeforeStopping(t *testing.T) {
	cases := map[string]struct {
		account string
		setup   func(t *testing.T, m accountMoveFixture)
		want    string
		sent    error
	}{
		"an account not configured": {account: "nowhere", want: "not configured", sent: ErrUnknownClaudeAccount},
		"the account it is on":      {account: "work", want: "already on", sent: ErrTaskResumeConflict},
		"an account with no login": {account: "spare", want: "no readable subscription login", sent: ErrTaskResumeConflict, setup: func(t *testing.T, m accountMoveFixture) {
			if err := os.Remove(filepath.Join(m.spare.ConfigDir, ".credentials.json")); err != nil {
				t.Fatal(err)
			}
		}},
		"a transcript that is not there": {account: "spare", want: "transcript", sent: ErrTaskResumeConflict, setup: func(t *testing.T, m accountMoveFixture) {
			if err := os.Remove(filepath.Join(m.work.ConfigDir, m.relative)); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			m := newAccountMoveFixture(t)
			if c.setup != nil {
				c.setup(t, m)
			}
			launches := len(m.tmux.sentLinesFor("legato-" + m.taskID))
			err := m.restartOn(c.account)
			if err == nil || !strings.Contains(err.Error(), c.want) || !errors.Is(err, c.sent) {
				t.Fatalf("restart on %s = %v, want a refusal (%v) saying %q", c.account, err, c.sent, c.want)
			}
			m.stillRunsOnWork(t, launches)
		})
	}
}

func TestRestartOnAccountRefusesAnAgentThatIsNotClaudeCode(t *testing.T) {
	f := newRestartFixture(t)
	ctx := context.Background()
	createTask(t, f.store, "task-s")
	if err := f.svc.SpawnAgent(ctx, "task-s", 0, 0, AgentSpawnOptions{AgentKind: "shell"}); err != nil {
		t.Fatal(err)
	}
	err := f.svc.(AccountSwitcher).RestartAgentOnAccount(ctx, "task-s", nil, "default")
	if !errors.Is(err, ErrAgentNotRestartable) || !strings.Contains(err.Error(), "Claude Code") {
		t.Fatalf("restart = %v, want a refusal naming Claude Code", err)
	}
	if !f.tmux.sessionAlive("legato-task-s") {
		t.Fatal("the agent was stopped")
	}
}

// Once the moved agent reports its conversation, every later resume
// (a reload, a review loop's author, a handoff's) finds it on the new
// account without being told.
func TestAMovedConversationResumesOnItsNewAccountAfterwards(t *testing.T) {
	m := newAccountMoveFixture(t)
	if err := m.restartOn("spare"); err != nil {
		t.Fatal(err)
	}
	m.reportAs(t, m.taskID, m.cwd, "conversation-1")

	if err := m.svc.RestartAgent(context.Background(), m.taskID, nil); err != nil {
		t.Fatal(err)
	}

	if got := m.account(t); got.Account != "spare" {
		t.Fatalf("account after a plain reload = %+v, want spare", got)
	}
	if launch := m.lastLaunch(t, m.taskID); !strings.Contains(launch, "CLAUDE_CONFIG_DIR="+shellWord(m.spare.ConfigDir)+" claude --resume conversation-1") {
		launches := m.tmux.sentLinesFor("legato-" + m.taskID)
		t.Fatalf("launches = %q", launches)
	}
	saved, err := m.svc.GetTaskResumeSession(context.Background(), m.taskID, "claude-code")
	if err != nil || saved.StorageDir != m.spare.ConfigDir || saved.AccountIdentity.Account != "spare" {
		t.Fatalf("saved conversation = %+v, %v", saved, err)
	}
}

// Going back to the first account brings the work done on the second with
// it; the first account's stale copy is set aside, not lost.
func TestMovingBackCarriesTheNewerConversation(t *testing.T) {
	m := newAccountMoveFixture(t)
	if err := m.restartOn("spare"); err != nil {
		t.Fatal(err)
	}
	m.reportAs(t, m.taskID, m.cwd, "conversation-1")
	m.writeConversation(t, m.spare.ConfigDir, "{\"type\":\"user\"}\n{\"type\":\"assistant\",\"on\":\"spare\"}\n")

	if err := m.restartOn("work"); err != nil {
		t.Fatal(err)
	}

	if got := m.account(t); got.Account != "work" {
		t.Fatalf("account = %+v, want work", got)
	}
	if got := m.read(t, m.work.ConfigDir); !strings.Contains(got, `"on":"spare"`) {
		t.Fatalf("work's transcript = %q, want the conversation as it went on on spare", got)
	}
	aside, _ := filepath.Glob(filepath.Join(m.work.ConfigDir, m.relative+".legato-replaced-*"))
	if len(aside) != 1 {
		t.Fatalf("set aside = %q, want work's stale copy", aside)
	}
}

func TestResumeInterruptedOnAccount(t *testing.T) {
	m := newAccountMoveFixture(t)
	m.crash()
	if _, err := m.interrupted().SweepInterruptedAgents(context.Background()); err != nil {
		t.Fatal(err)
	}

	list, err := m.interrupted().ListInterruptedAgents(context.Background())
	if err != nil || len(list) != 1 || list[0].Account == nil || *list[0].Account != "work" {
		t.Fatalf("interrupted = %+v, %v; want it listed on account work", list, err)
	}

	if err := m.svc.ResumeInterruptedAgentOnAccount(context.Background(), m.taskID, "spare"); err != nil {
		t.Fatal(err)
	}

	m.launchedOn(t, m.spare.ConfigDir)
	note := sentLineEventually(t, m.tmux, m.taskID, "[legato account] ")
	if !strings.Contains(note, "interrupted") {
		t.Fatalf("note %q does not say it was interrupted", note)
	}
	if got := m.account(t); got.Account != "spare" {
		t.Fatalf("account = %+v", got)
	}
	if list, _ := m.interrupted().ListInterruptedAgents(context.Background()); len(list) != 0 {
		t.Fatalf("still interrupted: %+v", list)
	}
}

func TestRestoreOnAccount(t *testing.T) {
	m := newAccountMoveFixture(t)
	ctx := context.Background()
	session, _ := m.store.GetAgentSessionByTaskID(ctx, m.taskID)
	if err := m.svc.KillAgent(ctx, m.taskID); err != nil {
		t.Fatal(err)
	}

	err := m.svc.RestoreConversation(ctx, ConversationRestore{
		TaskID: m.taskID, AgentKind: "claude-code", ProviderSessionID: "conversation-1",
		CWD: m.cwd, StorageDir: m.work.ConfigDir, ExecutionID: session.ExecutionID, Account: "spare",
	})
	if err != nil {
		t.Fatal(err)
	}

	m.launchedOn(t, m.spare.ConfigDir)
	note := sentLineEventually(t, m.tmux, m.taskID, "[legato account] ")
	if !strings.Contains(note, "session history") {
		t.Fatalf("note %q does not say it was restored", note)
	}
	if got := m.account(t); got.Account != "spare" {
		t.Fatalf("account = %+v", got)
	}
}

// The task's agent route resumes on another account only when asked to
// resume, with the account to move to.
func TestSpawnResumingOnAccount(t *testing.T) {
	m := newAccountMoveFixture(t)
	ctx := context.Background()
	if err := m.svc.KillAgent(ctx, m.taskID); err != nil {
		t.Fatal(err)
	}

	if err := m.svc.SpawnAgent(ctx, m.taskID, 0, 0, AgentSpawnOptions{AgentKind: "claude-code", SessionPolicy: "new", ResumeAccount: "spare"}); !errors.Is(err, ErrTaskResumeConflict) {
		t.Fatalf("a new session moving accounts = %v, want a refusal", err)
	}
	if err := m.svc.SpawnAgent(ctx, m.taskID, 0, 0, AgentSpawnOptions{SessionPolicy: "resume", ResumeAccount: "spare"}); err != nil {
		t.Fatal(err)
	}

	m.launchedOn(t, m.spare.ConfigDir)
	sentLineEventually(t, m.tmux, m.taskID, "[legato account] ")
	if got := m.account(t); got.Account != "spare" {
		t.Fatalf("account = %+v", got)
	}
}

func TestMovingToTheDefaultAccount(t *testing.T) {
	m := newAccountMoveFixture(t)

	if err := m.restartOn("default"); err != nil {
		t.Fatal(err)
	}

	home, _ := os.UserHomeDir()
	if got := m.account(t); got.Account != "" || got.ConfigDir != filepath.Join(home, ".claude") {
		t.Fatalf("account = %+v, want the default", got)
	}
	if got := m.read(t, filepath.Join(home, ".claude")); got != "{\"type\":\"user\"}\n" {
		t.Fatalf("copied transcript = %q", got)
	}
	sentLineEventually(t, m.tmux, m.taskID, "env -u CLAUDE_CONFIG_DIR claude --resume conversation-1")
}

func TestSessionHistoryRestoresOnAccount(t *testing.T) {
	m := newAccountMoveFixture(t)
	ctx := context.Background()
	if err := m.svc.KillAgent(ctx, m.taskID); err != nil {
		t.Fatal(err)
	}

	if _, err := m.history().RestoreOnAccount(ctx, m.conversationID(t, m.taskID, "conversation-1"), RestoreIntoTask, "spare"); err != nil {
		t.Fatal(err)
	}

	m.launchedOn(t, m.spare.ConfigDir)
	if got := m.account(t); got.Account != "spare" {
		t.Fatalf("account = %+v", got)
	}
}

// movedAndStopped moves the conversation to spare, lets its bridge report
// it there, and stops the agent: the same session ID is then in both
// accounts' history.
func (m accountMoveFixture) movedAndStopped(t *testing.T) {
	t.Helper()
	if err := m.restartOn("spare"); err != nil {
		t.Fatal(err)
	}
	m.reportAs(t, m.taskID, m.cwd, "conversation-1")
	if err := m.svc.KillAgent(context.Background(), m.taskID); err != nil {
		t.Fatal(err)
	}
	m.clearSent()
}

// A review loop resumes its stopped author on the account it moved to.
func TestAReviewLoopResumesAMovedAuthor(t *testing.T) {
	m := newAccountMoveFixture(t)
	m.movedAndStopped(t)
	caller := &ReviewRunCaller{engine: &ReviewPassService{db: m.store, opts: ReviewPassOptions{Agents: m.svc}}}

	if err := caller.ResumeAuthor(context.Background(), ReviewLoop{AuthorTaskID: m.taskID}); err != nil {
		t.Fatal(err)
	}

	m.launchedOn(t, m.spare.ConfigDir)
	if got := m.account(t); got.Account != "spare" {
		t.Fatalf("account = %+v, want spare", got)
	}
}

// The task's agent route resumes the saved conversation by its ID and
// storage, as GetTaskResumeSession gives them.
func TestAMovedConversationResumesFromItsSavedSelector(t *testing.T) {
	m := newAccountMoveFixture(t)
	m.movedAndStopped(t)
	ctx := context.Background()
	saved, err := m.svc.GetTaskResumeSession(ctx, m.taskID, "claude-code")
	if err != nil || saved == nil {
		t.Fatalf("saved = %+v, %v", saved, err)
	}

	err = m.svc.SpawnAgent(ctx, m.taskID, 0, 0, AgentSpawnOptions{AgentKind: "claude-code", SessionPolicy: "resume", ResumeSessionID: saved.ID, ResumeWorkingDir: saved.CWD, ResumeStorageDir: saved.StorageDir})
	if err != nil {
		t.Fatal(err)
	}

	m.launchedOn(t, m.spare.ConfigDir)
}
