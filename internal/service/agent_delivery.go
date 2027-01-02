package service

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	enginetmux "github.com/cpave3/legato/internal/engine/tmux"
)

// verifyPaneDelivery is shared by service messages and the engine's raw-key
// boundary (macros, voice, swarm notices, and the operator's prompt bar).
func (a *agentService) verifyPaneDelivery(name string) (err error) {
	commands, err := a.tmux.PaneCommands()
	if err != nil {
		return fmt.Errorf("message not delivered: verifying foreground agent: %w", err)
	}
	return a.verifyPaneCommand(name, commands[name])
}

func (a *agentService) verifyPaneCommand(name, command string) error {
	return a.verifyPane(name, command, false)
}

// verifyPromptAnswer checks an answer to a prompt the pane shows. It is
// verifyPaneCommand's check, except that a native agent may take it: the
// server presses only keys it has just read off the screen as one of the
// prompt's answers, for a prompt that never reached Legato natively. The
// tool itself must still be in the foreground, never its bridge or a shell.
func (a *agentService) verifyPromptAnswer(name, command string) error {
	return a.verifyPane(name, command, true)
}

func (a *agentService) verifyPane(name, command string, answering bool) (err error) {
	defer func() {
		if err != nil {
			log.Printf("agent input refused session=%s: %v", name, err)
		}
	}()
	ctx := context.Background()
	sessions, err := a.store.ListAgentSessions(ctx)
	if err != nil {
		return fmt.Errorf("message not delivered: reading agent session: %w", err)
	}
	for _, session := range sessions {
		if session.TmuxSession != name || session.Status != "running" {
			continue
		}

		if !agentForeground(session.AgentKind, command) {
			return a.refuseOtherForeground(ctx, session, name, command)
		}
		a.foregroundAgents.Store(session.ID, struct{}{})
		if !answering && (session.ChimeraEndpoint != nil || a.expectsNative(session)) {
			return fmt.Errorf("message not delivered: %s requires its native route; terminal input is disabled", name)
		}
		return nil
	}
	// The operator's own shell (LEG-1112) has no agent to protect: what
	// reaches it is the operator's typing from the web UI, the only caller
	// that names its session, since nothing resolves an agent to it.
	if isOperatorShellSession(name) {
		return nil
	}
	return fmt.Errorf("message not delivered: %s has no running agent", name)
}

// refuseOtherForeground says why input was not delivered when something other
// than the agent is in front, ending the session when the agent has gone.
func (a *agentService) refuseOtherForeground(ctx context.Context, session store.AgentSession, name, command string) error {
	// Native tools may have a bridge/runtime in the foreground, but
	// they must never receive raw keys, regardless of that process.
	if !enginetmux.IsShellCommand(command) && (session.ChimeraEndpoint != nil || a.expectsNative(session)) {
		return fmt.Errorf("message not delivered: %s requires its native route; terminal input is disabled", name)
	}
	if command != "" && a.agentStartupOver(session) {
		status := store.AgentSessionInterrupted
		if enginetmux.IsShellCommand(command) {
			returned, err := a.tmux.ShellReturned(name)
			if err != nil {
				return fmt.Errorf("message not delivered: verifying shell return: %w", err)
			}
			if !returned {
				return fmt.Errorf("message not delivered: %s foreground shell may still be running the agent", name)
			}
			status = "dead"
		}
		if err := a.endGoneSession(ctx, session, status); err != nil {
			return fmt.Errorf("message not delivered; ending agent: %w", err)
		}
	}
	return fmt.Errorf("message not delivered: %s foreground is %q, not agent %q", name, command, session.AgentKind)
}

func agentForeground(kind, command string) bool {
	command = filepath.Base(command)
	switch kind {
	case "claude-code":
		return command == "claude"
	case "chimera":
		return command == "chimera"
	case "codex":
		return command == "codex"
	case antigravityAgentKind, piAgentKind, quaverAgentKind:
		// The pane runs Legato's bridge, which reads what is typed there as
		// a message: never type into it while the bridge is bound.
		return false
	case "shell", "":
		// A manually started tool may live in a shell session. The shell itself
		// is never a message receiver.
		return command == "claude" || command == "chimera" || command == "codex"
	default:
		return command == kind && !enginetmux.IsShellCommand(command)
	}
}

func (a *agentService) expectsNative(session store.AgentSession) bool {
	if session.NativeOff {
		return false
	}
	binder, ok := a.resolveAdapter(session.AgentKind).(NativeBindingAdapter)
	return ok && binder.BindsNativeEndpoint()
}

func (a *agentService) agentStartupOver(session store.AgentSession) bool {
	if session.AgentKind == "shell" || session.AgentKind == "" {
		return true
	}
	if _, seen := a.foregroundAgents.Load(session.ID); seen {
		return true
	}
	started, err := time.Parse(time.RFC3339, session.StartedAt)
	if err != nil {
		started, err = time.Parse("2006-01-02 15:04:05", session.StartedAt)
	}
	if err != nil || time.Since(started) < 30*time.Second {
		return false
	}
	// Clone setup has its own completion gate; don't mistake it for exit.
	a.setupsMu.Lock()
	status := a.setups[session.TaskID]
	a.setupsMu.Unlock()
	if status != "" {
		if _, err := os.Stat(status); err != nil && time.Since(started) < cloneSetupTimeout {
			return false
		}
	}
	return true
}
