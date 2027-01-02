package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"

	"github.com/cpave3/legato/internal/engine/store"
)

// SlotShell is the slot the operator's own shell sits in, beside a card's
// agents (LEG-1112). No agent starts there: ValidateAgentSlot refuses it.
const SlotShell = "shell"

// operatorShellDirEnv names the shell's folder in its tmux session's
// environment, where List reads it back. It is set after the shell starts,
// so the shell itself never sees it.
const operatorShellDirEnv = "LEGATO_SHELL_DIR"

var (
	// ErrShellNoAgent refuses a shell for a task with no agent to take the
	// folder of.
	ErrShellNoAgent = errors.New("this task has no agent, so there is no folder to open a shell in")
	// ErrShellNoFolder refuses a shell for an agent with no working folder
	// recorded, or one whose folder is gone.
	ErrShellNoFolder = errors.New("the agent has no working folder recorded")
	// ErrShellNotOpen is Close of a shell that is not open.
	ErrShellNotOpen = errors.New("no shell is open on this task")
)

// OperatorShell is the operator's shell in a card's shell slot: AgentID is
// its address (<task>_shell), which the web UI's terminal takes as any
// agent's.
type OperatorShell struct {
	AgentID     string
	TaskID      string
	Title       string
	TmuxSession string
	WorkingDir  string
	// Command is what runs in front in its pane, when tmux says.
	Command string
}

// OperatorShellTmux is what the shells need of tmux.
type OperatorShellTmux interface {
	Spawn(name, workDir string, width, height int, envVars ...string) error
	RunInPane(name string, argv []string, envVars ...string) error
	IsAlive(name string) (bool, error)
	Kill(name string) error
	ListSessions() ([]string, error)
	SetEnv(sessionName, key, value string) error
}

// shellSessionEnvironment reads a tmux session's environment, where a
// shell's folder is kept.
type shellSessionEnvironment interface {
	SessionEnvironment(name string) ([]string, error)
}

// shellPaneCommands says what runs in front in each session's pane.
type shellPaneCommands interface {
	PaneCommands() (map[string]string, error)
}

// OperatorShells opens the operator's own shell in the folder an agent
// works in (LEG-1112). It runs as Legato's own processes do: the operator's
// login shell with Legato's environment, outside the sandbox, with none of
// what an agent is given (launch prompt, MCP tools, hooks, broker,
// credentials). It is not an agent: it has no agent session and no
// execution, only its tmux session, so work state, Attention, the stall
// clock, workflows, review loops and the Reeve never see it.
type OperatorShells struct {
	db   *store.Store
	tmux OperatorShellTmux
	// environ is Legato's own environment; os.Environ outside tests.
	environ func() []string
	mu      sync.Mutex
}

func NewOperatorShells(db *store.Store, tmux OperatorShellTmux) *OperatorShells {
	return &OperatorShells{db: db, tmux: tmux, environ: os.Environ}
}

// IsOperatorShell says whether an agent ID addresses a card's shell slot.
func IsOperatorShell(agentID string) bool {
	_, slot := SplitAgentID(agentID)
	return slot == SlotShell
}

// Open opens the shell of the card agentID works on, in that agent's
// working folder, or returns the one open already (existing true). cols and
// rows size it; zero leaves tmux's default.
func (s *OperatorShells) Open(ctx context.Context, agentID string, cols, rows int) (OperatorShell, bool, error) {
	taskID, slot := SplitAgentID(agentID)
	shell := s.shellOf(ctx, taskID)
	s.mu.Lock()
	defer s.mu.Unlock()
	if alive, err := s.tmux.IsAlive(shell.TmuxSession); err == nil && alive {
		shell.WorkingDir = s.dirOf(shell.TmuxSession)
		return shell, true, nil
	}
	if slot == SlotShell {
		return OperatorShell{}, false, ErrShellNotOpen
	}
	dir, err := s.agentFolder(ctx, taskID, slot)
	if err != nil {
		return OperatorShell{}, false, err
	}
	env := s.shellEnv()
	// A session left by a shell that tmux still lists as dead is cleared.
	_ = s.tmux.Kill(shell.TmuxSession)
	if err := s.tmux.Spawn(shell.TmuxSession, dir, cols, rows, env...); err != nil {
		return OperatorShell{}, false, fmt.Errorf("starting the shell: %w", err)
	}
	argv := loginShell(env)
	if err := s.tmux.RunInPane(shell.TmuxSession, argv, env...); err != nil {
		_ = s.tmux.Kill(shell.TmuxSession)
		return OperatorShell{}, false, fmt.Errorf("starting the shell: %w", err)
	}
	// codeeval-ignore lost-errors/log-and-continue: only List's folder reads it; the shell runs without it
	_ = s.tmux.SetEnv(shell.TmuxSession, operatorShellDirEnv, dir)
	shell.WorkingDir = dir
	return shell, false, nil
}

// Close ends the shell of the card agentID names (the shell's own ID, or
// one of the card's agents'). The card's agents are left as they are.
func (s *OperatorShells) Close(ctx context.Context, agentID string) error {
	taskID, _ := SplitAgentID(agentID)
	name := AgentTmuxSession(taskID, SlotShell)
	s.mu.Lock()
	defer s.mu.Unlock()
	if alive, err := s.tmux.IsAlive(name); err != nil || !alive {
		return ErrShellNotOpen
	}
	return s.tmux.Kill(name)
}

// List is the shells open now, by task. A shell whose tmux session has ended
// (the operator exited it) is not listed: tmux is its only record.
func (s *OperatorShells) List(ctx context.Context) ([]OperatorShell, error) {
	names, err := s.tmux.ListSessions()
	if err != nil {
		return nil, err
	}
	var commands map[string]string
	if panes, ok := s.tmux.(shellPaneCommands); ok {
		commands, _ = panes.PaneCommands()
	}
	var shells []OperatorShell
	for _, name := range names {
		key, ok := strings.CutPrefix(name, "legato-")
		if !ok {
			continue
		}
		taskID, slot := SplitAgentID(key)
		if slot != SlotShell || taskID == "" {
			continue
		}
		shell := s.shellOf(ctx, taskID)
		shell.WorkingDir = s.dirOf(name)
		shell.Command = commands[name]
		shells = append(shells, shell)
	}
	sort.Slice(shells, func(i, j int) bool { return shells[i].TaskID < shells[j].TaskID })
	return shells, nil
}

// isOperatorShellSession says whether a tmux session is a card's shell.
func isOperatorShellSession(name string) bool {
	key, ok := strings.CutPrefix(name, "legato-")
	return ok && IsOperatorShell(key)
}

func (s *OperatorShells) shellOf(ctx context.Context, taskID string) OperatorShell {
	shell := OperatorShell{AgentID: AgentSlotKey(taskID, SlotShell), TaskID: taskID, TmuxSession: AgentTmuxSession(taskID, SlotShell)}
	if task, err := s.db.GetTask(ctx, taskID); err == nil {
		shell.Title = task.Title
	}
	return shell
}

// agentFolder is the working folder of the agent of one of the task's
// slots: the one running, else the newest that ran.
func (s *OperatorShells) agentFolder(ctx context.Context, taskID, slot string) (string, error) {
	session, err := s.db.GetAgentSessionInSlot(ctx, taskID, slot)
	if errors.Is(err, store.ErrNotFound) {
		session, err = s.db.LatestAgentSessionInSlot(ctx, taskID, slot)
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		return "", ErrShellNoAgent
	case err != nil:
		return "", err
	case session.WorkingDir == "":
		return "", ErrShellNoFolder
	}
	if info, err := os.Stat(session.WorkingDir); err != nil || !info.IsDir() {
		return "", fmt.Errorf("%w: %s is no longer there", ErrShellNoFolder, session.WorkingDir)
	}
	return session.WorkingDir, nil
}

func (s *OperatorShells) dirOf(name string) string {
	reader, ok := s.tmux.(shellSessionEnvironment)
	if !ok {
		return ""
	}
	env, err := reader.SessionEnvironment(name)
	if err != nil {
		return ""
	}
	for _, entry := range env {
		if dir, ok := strings.CutPrefix(entry, operatorShellDirEnv+"="); ok {
			return dir
		}
	}
	return ""
}

// shellEnv is Legato's own environment for the operator's shell, without
// what would make it look like an agent's (Legato's session variables, a
// LEGATO_HOME aside) or like a pane of another tmux client.
func (s *OperatorShells) shellEnv() []string {
	var env []string
	for _, entry := range s.environ() {
		key, _, _ := strings.Cut(entry, "=")
		switch {
		case key == "TMUX", key == "TMUX_PANE":
			continue
		case strings.HasPrefix(key, "LEGATO_") && key != "LEGATO_HOME":
			continue
		}
		env = append(env, entry)
	}
	return env
}

// loginShell runs the operator's login shell ($SHELL, else sh) with SHELL
// set to it: tmux gives a pane SHELL from its own environment, over the
// one it is asked for, so env sets it again and execs the shell.
func loginShell(env []string) []string {
	shell := "/bin/sh"
	for _, entry := range env {
		if value, ok := strings.CutPrefix(entry, "SHELL="); ok && value != "" {
			shell = value
		}
	}
	return []string{"env", "SHELL=" + shell, shell, "-l"}
}
