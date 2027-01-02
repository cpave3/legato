package main

import (
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/engine/tmux"
	"github.com/cpave3/legato/internal/server"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/tui"
)

type ptyAttacher interface {
	AttachPTY(name string, cols, rows int) (*tmux.PTY, error)
}

// terminalAttacher lets the web server attach a tmux client to an agent's
// session on a pty. A manager that cannot attach gives no terminal.
func terminalAttacher(m any) server.TerminalAttacher {
	a, ok := m.(ptyAttacher)
	if !ok || a == nil {
		return nil
	}
	return func(name string, cols, rows int) (server.TerminalSession, error) {
		p, err := a.AttachPTY(name, cols, rows)
		if err != nil {
			return nil, err
		}
		return p, nil
	}
}

// operatorShells are the operator's own shells beside agents (LEG-1112),
// started on this machine's tmux, for the web server; none without tmux.
func operatorShells(db *store.Store, m service.TmuxManager) server.OperatorShells {
	if m == nil {
		return nil
	}
	return service.NewOperatorShells(db, m)
}

// tuiOperatorShells are the same shells for the TUI's $ key.
func tuiOperatorShells(db *store.Store, m service.TmuxManager) tui.OperatorShells {
	if m == nil {
		return nil
	}
	return service.NewOperatorShells(db, m)
}
