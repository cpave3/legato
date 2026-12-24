package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/cpave3/legato/internal/engine/chimera"
	"github.com/cpave3/legato/internal/engine/prompt"
)

type operatorWordsKey struct{}

// WithOperatorWords marks the message sent with ctx as the operator's own:
// typed, dictated or picked by them in Legato. Claude Code refuses every
// message a plugin submits once its session was stopped from the terminal,
// until a person types; a marked message is then typed for the operator, and
// any other waits (LEG-1122). Only a place the operator's words enter Legato
// may mark: never one an agent, the Reeve or a timer can reach.
func WithOperatorWords(ctx context.Context) context.Context {
	return context.WithValue(ctx, operatorWordsKey{}, true)
}

// operatorWrote says whether text was sent with ctx as the operator's own. A
// text with one of Legato's tags never was.
func operatorWrote(ctx context.Context, text string) bool {
	marked, _ := ctx.Value(operatorWordsKey{}).(bool)
	return marked && IsOperatorText(text)
}

// PostNativeMessage sends a message to the native session of an agent of kind,
// saying so when it is the operator's own. Only Claude Code's bridge is told:
// no other endpoint has a use for it.
func PostNativeMessage(ctx context.Context, client *chimera.Client, kind, sessionID, message string) error {
	if kind == "claude-code" && operatorWrote(ctx, message) {
		return client.PostOperatorMessage(ctx, sessionID, message)
	}
	return client.PostMessage(ctx, sessionID, message)
}

func (a *ChimeraInteractionAdapter) post(ctx context.Context, client *chimera.Client, taskID, sessionID, message string) error {
	session, err := slotSession(ctx, a.store, taskID)
	if err != nil {
		return err
	}
	return PostNativeMessage(ctx, client, session.AgentKind, sessionID, message)
}

// ErrNotAtMessageBox is an agent whose terminal shows something other than its
// message box, which would take a typed message as its answer.
var ErrNotAtMessageBox = errors.New("its terminal is not at the message box: finish what it shows there, then send the message again")

// OperatorTyper types the operator's message into an agent's terminal.
type OperatorTyper interface {
	TypeOperatorMessage(ctx context.Context, taskID, executionID, text string) error
}

type messageTyper interface {
	TypeMessage(name, text string, ready func(command, screen string) error) error
}

// TypeOperatorMessage types a message the operator wrote into the terminal of
// the Claude Code agent of executionID, as a paste and an Enter. Its caller
// vouches that the words are the operator's: Claude Code reads them as typed by
// a person, and goes on after a stop because of them.
func (a *agentService) TypeOperatorMessage(ctx context.Context, taskID, executionID, text string) error {
	session, err := a.store.GetRunningAgentSession(ctx, taskID, executionID)
	if err != nil {
		return fmt.Errorf("reading the agent's session: %w", err)
	}
	if session.AgentKind != "claude-code" || session.ExecutionID != executionID {
		return fmt.Errorf("execution %s is not a running Claude Code agent of task %s", executionID, taskID)
	}
	typer, ok := a.tmux.(messageTyper)
	if !ok {
		return errors.New("this Legato cannot type into the agent's terminal")
	}
	return typer.TypeMessage(session.TmuxSession, text, func(command, screen string) error {
		// tmux sees a sandboxed agent as the sandbox it runs in.
		if command != "claude" && !(session.Sandboxed && command == "bwrap") {
			return fmt.Errorf("its terminal shows %q, not Claude Code", command)
		}
		if !prompt.AtMessageBox(screen) {
			return ErrNotAtMessageBox
		}
		return nil
	})
}
