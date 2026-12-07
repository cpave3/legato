package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	enginetmux "github.com/cpave3/legato/internal/engine/tmux"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

func TestMessageToExitedAgentIsNotTypedAndEndsSession(t *testing.T) {
	t.Parallel()
	svc, s, mt := newTestAgentService(t)
	ctx := context.Background()
	createTask(t, s, "shell-target")
	if err := svc.SpawnAgent(ctx, "shell-target", 0, 0); err != nil {
		t.Fatal(err)
	}
	mt.mu.Lock()
	mt.paneCommands = map[string]string{"legato-shell-target": "zsh"}
	mt.mu.Unlock()
	err := svc.(*agentService).QueueMessage(ctx, "shell-target", "touch /tmp/LEG-192-must-not-run")
	if err == nil || !strings.Contains(err.Error(), "not delivered") {
		t.Fatalf("delivery = %v; want refusal", err)
	}
	if got := mt.sentMultilineFor("legato-shell-target"); len(got) != 0 {
		t.Fatalf("typed into shell: %v", got)
	}
	sessions, err := s.GetAgentSessionByTmuxName(ctx, "legato-shell-target")
	if err != nil {
		t.Fatal(err)
	}
	if sessions.Status == "running" {
		t.Fatalf("sessions = %+v; want ended", sessions)
	}
}

func TestLaunchMessageToShellIsRetained(t *testing.T) {
	t.Parallel()
	svc, s, mt := newTestAgentService(t)
	ctx := context.Background()
	createTask(t, s, "launch-shell")
	if err := svc.SpawnAgent(ctx, "launch-shell", 0, 0); err != nil {
		t.Fatal(err)
	}
	session, err := s.GetAgentSessionByTaskID(ctx, "launch-shell")
	if err != nil {
		t.Fatal(err)
	}
	a := svc.(*agentService)
	mt.mu.Lock()
	mt.paneCommands = map[string]string{session.TmuxSession: "bash"}
	mt.mu.Unlock()
	kept := []store.LaunchMessage{{ExecutionID: session.ExecutionID, TaskID: session.TaskID, TmuxSession: session.TmuxSession, Owner: a.launchOwner, Message: "echo must-not-run"}}
	if err := s.InsertLaunchMessages(ctx, kept); err != nil {
		t.Fatal(err)
	}
	a.deliverLaunchMessages(ctx, session.ExecutionID, session.TaskID, session.TmuxSession, nil, kept, "")
	pending, err := s.ListLaunchMessages(ctx)
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending = %v, %v; want retained message", pending, err)
	}
	if lines := mt.sentLinesFor(session.TmuxSession); len(lines) != 0 {
		t.Fatalf("typed into shell: %v", lines)
	}
}

func TestExitedWorkflowAgentFailsItsWaitingStep(t *testing.T) {
	t.Parallel()
	agents, s, mt := newTestAgentService(t)
	ctx := context.Background()
	workflows := NewWorkflowService(s, []WorkflowExecutor{NewAgentRunExecutor(NewWorkflowAgentRunner(agents, s))})
	def, err := workflowengine.Parse("exit.yaml", []byte(`
schema_version: 1
name: exit
title: Exit
steps:
 - id: run
   title: Run
   type: agent.run
   with: {prompt: Work, agent: claude-code}
`))
	if err != nil {
		t.Fatal(err)
	}
	view, err := workflows.Start(ctx, def, nil)
	if err != nil {
		t.Fatal(err)
	}
	attempt := view.Attempts[0]
	if attempt.Status != "waiting_agent" {
		t.Fatalf("attempt = %+v", attempt)
	}
	// First observe the real workflow-owned session running its tool.
	if err := agents.ReconcileSessions(ctx); err != nil {
		t.Fatal(err)
	}
	mt.mu.Lock()
	mt.paneCommands = map[string]string{attempt.TmuxSession: "zsh"}
	mt.mu.Unlock()
	if err := agents.ReconcileSessions(ctx); err != nil {
		t.Fatal(err)
	}
	after, err := workflows.Show(ctx, view.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Attempts[0].Status != "failed" || after.Run.Status != "failed" {
		t.Fatalf("run = %+v; want failure instead of waiting_agent", after)
	}
	if !mt.sessionAlive(attempt.TmuxSession) {
		t.Fatal("exit reconciliation must leave the shell alone")
	}
}

// Exercise the raw tmux entry point used by the prompt bar and macros, not
// just the service's SendMessage preflight. This executable is the tmux boundary.
func TestRawKeysUseAgentLifecycleGuard(t *testing.T) {
	_, s, _ := newTestAgentService(t)
	ctx := context.Background()
	createTask(t, s, "raw-target")
	dir := t.TempDir()
	commandFile := filepath.Join(dir, "foreground")
	sentFile := filepath.Join(dir, "sent")
	script := filepath.Join(dir, "tmux")
	if err := os.WriteFile(commandFile, []byte("claude"), 0600); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`#!/bin/sh
case "$1" in
 display-message) printf '%%s ' '%%7'; cat %q ;;
 send-keys) printf '%%s\n' "$*" >> %q ;;
 *) exit 1 ;;
esac
`, commandFile, sentFile)
	if err := os.WriteFile(script, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	manager, err := enginetmux.New(enginetmux.Options{LookPath: func(string) (string, error) { return script, nil }})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.InsertAgentSession(ctx, store.AgentSession{TaskID: "raw-target", TmuxSession: "legato-raw-target", AgentKind: "claude-code", Status: "running", StartedAt: "2000-01-01 00:00:00"}); err != nil {
		t.Fatal(err)
	}
	_ = NewAgentService(s, manager, dir)
	if err := manager.SendKeysMultiline("legato-raw-target", "one\ntwo"); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(sentFile)
	if err != nil || !strings.Contains(string(before), "-t %7 -- [swarm event b64:") {
		t.Fatalf("delivery = %s, %v", before, err)
	}
	// Missing process identity is a refusal, not evidence that the agent exited.
	if err := os.Remove(commandFile); err != nil {
		t.Fatal(err)
	}
	if err := manager.SendKey("legato-raw-target", "Enter"); err == nil {
		t.Fatal("failed foreground probe accepted keys")
	}
	session, err := s.GetAgentSessionByTmuxName(ctx, "legato-raw-target")
	if err != nil || session.Status != "running" {
		t.Fatalf("probe error ended agent: %+v, %v", session, err)
	}
	if err := os.WriteFile(commandFile, []byte("claude"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateChimeraDiscovery(ctx, "raw-target", "native-raw", "http://127.0.0.1:1"); err != nil {
		t.Fatal(err)
	}
	if err := manager.SendKey("legato-raw-target", "Enter"); err == nil {
		t.Fatal("bound agent accepted raw keys")
	}
	if _, err := s.ClearChimeraDiscoveryForSession(ctx, session.ID, "native-raw", "http://127.0.0.1:1"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(commandFile, []byte("zsh"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, send := range []func() error{
		func() error { return manager.SendKeys("legato-raw-target", "echo unsafe") },
		func() error { return manager.SendKey("legato-raw-target", "Enter") },
		func() error { return manager.SendKeysLine("legato-raw-target", "echo unsafe") },
		func() error { return manager.SendKeysMultiline("legato-raw-target", "one\ntwo") },
	} {
		if err := send(); err == nil {
			t.Fatal("shell accepted raw keys")
		}
	}
	after, err := os.ReadFile(sentFile)
	if err != nil || string(after) != string(before) {
		t.Fatalf("keys emitted after exit: %s, %v", after, err)
	}
	session, err = s.GetAgentSessionByTmuxName(ctx, "legato-raw-target")
	// This fixture supplies a pane ID, not a root process identity. A shell
	// name still refuses input, but cannot by itself prove that the tool exited.
	if err != nil || session.Status != "running" {
		t.Fatalf("session = %+v, %v", session, err)
	}
}

func TestNativeLaunchFailureRetainsMessageWithoutTyping(t *testing.T) {
	svc, s, mt := newNativeLaunchService(t, t.TempDir())
	ctx := context.Background()
	createTask(t, s, "native-failure")
	if err := svc.SpawnAgent(ctx, "native-failure", 0, 0); err != nil {
		t.Fatal(err)
	}
	session, err := s.GetAgentSessionByTaskID(ctx, "native-failure")
	if err != nil {
		t.Fatal(err)
	}
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	defer failing.Close()
	if err := s.UpdateChimeraDiscovery(ctx, session.TaskID, "native-failure", failing.URL); err != nil {
		t.Fatal(err)
	}
	a := svc.(*agentService)
	kept := []store.LaunchMessage{{ExecutionID: session.ExecutionID, TaskID: session.TaskID, TmuxSession: session.TmuxSession, Owner: a.launchOwner, Message: "echo must-not-type"}}
	if err := s.InsertLaunchMessages(ctx, kept); err != nil {
		t.Fatal(err)
	}
	before := len(mt.sentLinesFor(session.TmuxSession))
	a.deliverLaunchMessages(ctx, session.ExecutionID, session.TaskID, session.TmuxSession, a.adapter, kept, "")
	pending, err := s.ListLaunchMessages(ctx)
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending = %v, %v", pending, err)
	}
	if got := mt.sentLinesFor(session.TmuxSession); len(got) != before {
		t.Fatalf("typed native failure: %v", got)
	}
}

func TestExitedBorrowedAgentFailsItsWaitingInterview(t *testing.T) {
	t.Parallel()
	agents, s, mt := newTestAgentService(t)
	ctx := context.Background()
	createTask(t, s, "interview-target")
	if err := agents.SpawnAgent(ctx, "interview-target", 0, 0); err != nil {
		t.Fatal(err)
	}
	interview := NewAgentInterviewExecutor(&fakeReflectionRequestCreator{}, NewWorkflowAgentRunner(agents, s), s)
	workflows := NewWorkflowService(s, []WorkflowExecutor{interview})
	def, err := workflowengine.Parse("interview-exit.yaml", []byte(`
schema_version: 1
name: interview-exit
title: Interview exit
inputs:
  task: {type: task, required: true}
steps:
  - id: interview
    type: agent.interview
    with: {task: "${{ workflow.inputs.task }}"}
    outputs:
      available: {type: boolean}
      reason: {type: string}
      request_id: {type: string}
`))
	if err != nil {
		t.Fatal(err)
	}
	view, err := workflows.Start(ctx, def, map[string]string{"task": "interview-target"})
	if err != nil {
		t.Fatal(err)
	}
	if view.Attempts[0].Status != "waiting_agent" {
		t.Fatalf("attempt = %+v", view.Attempts[0])
	}
	mt.mu.Lock()
	mt.paneCommands = map[string]string{"legato-interview-target": "bash"}
	mt.mu.Unlock()
	if err := agents.ReconcileSessions(ctx); err != nil {
		t.Fatal(err)
	}
	after, err := workflows.Show(ctx, view.Run.ID)
	if err != nil || after.Run.Status != "failed" {
		t.Fatalf("run = %+v, %v; want failed interview", after, err)
	}
}

// A native agent never takes raw keys, but a prompt its terminal shows that
// never reached Legato natively is answered through AnswerPrompt: only while
// the tool itself is in the foreground (LEG-688).
func TestANativeAgentsTerminalPromptIsAnsweredOnlyWithTheToolInFront(t *testing.T) {
	_, s, _ := newTestAgentService(t)
	ctx := context.Background()
	createTask(t, s, "answer-target")
	dir := t.TempDir()
	commandFile := filepath.Join(dir, "foreground")
	sentFile := filepath.Join(dir, "sent")
	script := filepath.Join(dir, "tmux")
	if err := os.WriteFile(commandFile, []byte("claude"), 0600); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`#!/bin/sh
case "$1" in
 display-message) printf '%%s ' '%%7'; cat %q ;;
 send-keys) printf '%%s\n' "$*" >> %q ;;
 *) exit 1 ;;
esac
`, commandFile, sentFile)
	if err := os.WriteFile(script, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	manager, err := enginetmux.New(enginetmux.Options{LookPath: func(string) (string, error) { return script, nil }})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.InsertAgentSession(ctx, store.AgentSession{TaskID: "answer-target", TmuxSession: "legato-answer-target", AgentKind: "claude-code", Status: "running", StartedAt: "2000-01-01 00:00:00"}); err != nil {
		t.Fatal(err)
	}
	_ = NewAgentService(s, manager, dir)
	if err := s.UpdateChimeraDiscovery(ctx, "answer-target", "native-answer", "http://127.0.0.1:1"); err != nil {
		t.Fatal(err)
	}

	if err := manager.SendKey("legato-answer-target", "Enter"); err == nil {
		t.Fatal("a native agent took raw keys")
	}
	if err := manager.AnswerPrompt("legato-answer-target", []string{"Down", "Down"}, "Purple", true); err != nil {
		t.Fatalf("answer refused: %v", err)
	}
	sent, err := os.ReadFile(sentFile)
	if err != nil {
		t.Fatal(err)
	}
	want := "send-keys -t %7 Down\nsend-keys -t %7 Down\nsend-keys -t %7 -l -- Purple\nsend-keys -t %7 Enter\n"
	if string(sent) != want {
		t.Fatalf("sent = %q, want %q", sent, want)
	}

	// Anything else in front, the bridge or a shell, takes no answer.
	for _, foreground := range []string{"node", "zsh"} {
		if err := os.WriteFile(commandFile, []byte(foreground), 0600); err != nil {
			t.Fatal(err)
		}
		if err := manager.AnswerPrompt("legato-answer-target", []string{"Enter"}, "", false); err == nil {
			t.Fatalf("%s in front took an answer", foreground)
		}
	}
	after, err := os.ReadFile(sentFile)
	if err != nil || string(after) != want {
		t.Fatalf("keys emitted with another foreground: %q, %v", after, err)
	}
}

// sandboxedPane is an agent session whose pane has bwrap in front, as a
// sandboxed agent's has: the pane's shell (PID 10) starts bwrap with job
// control. The process table under it is what each case sets; the keys
// sent to the pane are recorded.
type sandboxedPane struct {
	manager *enginetmux.Manager
	store   *store.Store
	table   []enginetmux.Process
	sent    string
}

func newSandboxedPane(t *testing.T, session store.AgentSession) *sandboxedPane {
	t.Helper()
	_, s, _ := newTestAgentService(t)
	ctx := context.Background()
	createTask(t, s, session.TaskID)
	dir := t.TempDir()
	pane := &sandboxedPane{store: s, sent: filepath.Join(dir, "sent")}
	script := filepath.Join(dir, "tmux")
	body := fmt.Sprintf(`#!/bin/sh
case "$1 $5" in
 "display-message #{pane_pid}") echo 10 ;;
 display-message*) echo '%%7 bwrap' ;;
 send-keys*) printf '%%s\n' "$*" >> %q ;;
 *) exit 1 ;;
esac
`, pane.sent)
	if err := os.WriteFile(script, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	manager, err := enginetmux.New(enginetmux.Options{
		LookPath:  func(string) (string, error) { return script, nil },
		Processes: func() ([]enginetmux.Process, error) { return pane.table, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	pane.manager = manager
	session.Status, session.Sandboxed, session.StartedAt = "running", true, "2000-01-01 00:00:00"
	if err := s.InsertAgentSession(ctx, session); err != nil {
		t.Fatal(err)
	}
	_ = NewAgentService(s, manager, dir)
	return pane
}

func (p *sandboxedPane) keys(t *testing.T) string {
	t.Helper()
	sent, err := os.ReadFile(p.sent)
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(sent)
}

// Process tables under a sandboxed pane's shell (zsh, PID 10).
func underBwrap(chain ...string) []enginetmux.Process {
	procs := []enginetmux.Process{{PID: 10, PPID: 1, Name: "zsh"}}
	for i, name := range chain {
		procs = append(procs, enginetmux.Process{PID: 11 + i, PPID: 10 + i, Name: name})
	}
	return procs
}

// The tables the guards must refuse: nothing under bwrap is surely the tool
// (LEG-874; LEG-192: never type into a bare shell).
func sandboxRefusals() map[string][]enginetmux.Process {
	return map[string][]enginetmux.Process{
		// The tool exited and left a shell, or clone setup runs: the walk
		// names the shell, which never takes keys.
		"bwrap, then bash (the tool exited)": underBwrap("bwrap", "bwrap", "bash"),
		"bwrap, then sh (clone setup)":       underBwrap("bwrap", "bwrap", "sh"),
		"outer bwrap with two children":      append(underBwrap("bwrap", "claude"), enginetmux.Process{PID: 20, PPID: 11, Name: "claude"}),
		"inner bwrap with two children":      append(underBwrap("bwrap", "bwrap", "claude"), enginetmux.Process{PID: 20, PPID: 12, Name: "bash"}),
		"bwrap with no child":                underBwrap("bwrap"),
		"the pane's shell has two children":  append(underBwrap("bwrap", "claude"), enginetmux.Process{PID: 20, PPID: 10, Name: "sleep"}),
		"no process table":                   nil,
	}
}

// A sandboxed native agent's terminal prompt is answered through bwrap (an
// option, typed text and Esc), while plain keys stay refused. Nested
// bwraps are handled on purpose: in a PID namespace bwrap forks a second
// one, so the walk follows any depth while each has one child (LEG-874).
func TestASandboxedNativeAgentsTerminalPromptIsAnsweredThroughBwrap(t *testing.T) {
	pane := newSandboxedPane(t, store.AgentSession{TaskID: "sandboxed-answer", TmuxSession: "legato-sandboxed-answer", AgentKind: "claude-code"})
	if err := pane.store.UpdateChimeraDiscovery(context.Background(), "sandboxed-answer", "native-answer", "http://127.0.0.1:1"); err != nil {
		t.Fatal(err)
	}
	const name = "legato-sandboxed-answer"
	want := ""
	for chain, procs := range map[string][]enginetmux.Process{
		"bwrap, bwrap, claude":        append(underBwrap("bwrap", "bwrap", "claude"), enginetmux.Process{PID: 20, PPID: 13, Name: "legato"}),
		"bwrap, bwrap, bwrap, claude": underBwrap("bwrap", "bwrap", "bwrap", "claude"),
	} {
		pane.table = procs
		if err := pane.manager.AnswerPrompt(name, []string{"Down"}, "", false); err != nil {
			t.Fatalf("%s: option refused: %v", chain, err)
		}
		if err := pane.manager.AnswerPrompt(name, []string{"Down", "Down"}, "Purple", true); err != nil {
			t.Fatalf("%s: typed answer refused: %v", chain, err)
		}
		if err := pane.manager.AnswerPrompt(name, []string{"Escape"}, "", false); err != nil {
			t.Fatalf("%s: Esc refused: %v", chain, err)
		}
		if err := pane.manager.SendKey(name, "Enter"); err == nil {
			t.Fatalf("%s: a sandboxed native agent took raw keys", chain)
		}
		want += "send-keys -t %7 Down\n" +
			"send-keys -t %7 Down\nsend-keys -t %7 Down\nsend-keys -t %7 -l -- Purple\nsend-keys -t %7 Enter\n" +
			"send-keys -t %7 Escape\n"
		if got := pane.keys(t); got != want {
			t.Fatalf("%s: sent = %q; want %q", chain, got, want)
		}
	}

	for name_, procs := range sandboxRefusals() {
		pane.table = procs
		if err := pane.manager.AnswerPrompt(name, []string{"Enter"}, "", false); err == nil {
			t.Fatalf("%s: an answer was delivered", name_)
		}
	}
	if got := pane.keys(t); got != want {
		t.Fatalf("keys sent with no tool in front: %q", got)
	}
}

// Without a native route a sandboxed agent's messages go to its terminal:
// through bwrap to the tool, and to nothing else under it (LEG-874).
func TestASandboxedTerminalAgentTakesKeysOnlyWithTheToolUnderBwrap(t *testing.T) {
	const name = "legato-sandboxed-keys"
	session := store.AgentSession{TaskID: "sandboxed-keys", TmuxSession: name, AgentKind: "claude-code", NativeOff: true}
	pane := newSandboxedPane(t, session)
	pane.table = underBwrap("bwrap", "bwrap", "claude")
	if err := pane.manager.SendKey(name, "Enter"); err != nil {
		t.Fatalf("the tool under bwrap was refused: %v", err)
	}
	if got := pane.keys(t); got != "send-keys -t %7 Enter\n" {
		t.Fatalf("sent = %q", got)
	}

	// A session of its own for each case: a refusal may end a session whose
	// foreground is not the agent, and an ended session refuses anything.
	for case_, procs := range sandboxRefusals() {
		pane := newSandboxedPane(t, session)
		pane.table = procs
		err := pane.manager.SendKey(name, "Enter")
		if err == nil {
			t.Fatalf("%s: keys were delivered", case_)
		}
		if strings.Contains(err.Error(), "has no running agent") {
			t.Fatalf("%s: refused only because the session had ended: %v", case_, err)
		}
		if got := pane.keys(t); got != "" {
			t.Fatalf("%s: keys sent with no tool in front: %q", case_, got)
		}
	}
}
