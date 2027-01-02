package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/service"
)

// OperatorShells are the operator's own shells beside a card's agents
// (service.OperatorShells, LEG-1112).
type OperatorShells interface {
	Open(ctx context.Context, agentID string, cols, rows int) (service.OperatorShell, bool, error)
	Close(ctx context.Context, agentID string) error
	List(ctx context.Context) ([]service.OperatorShell, error)
}

// SetOperatorShells enables POST and DELETE /api/agents/{task_id}/shell and
// lists the open shells with the agents.
func (s *Server) SetOperatorShells(shells OperatorShells) { s.shells = shells }

// shellWatchInterval is how often an open shell's tmux session is checked,
// so the agent lists drop it once the operator exits it.
var shellWatchInterval = 2 * time.Second

// shellWatchFailures is how many failed checks in a row end a watch.
const shellWatchFailures = 5

// operatorShellHandler serves /api/agents/{task_id}/shell. POST opens the
// shell of the card the agent works on, in that agent's working folder, or
// answers with the one open already (existing): {agent_id, task_id,
// tmux_session, working_dir, existing}. Its optional body {cols, rows}
// sizes a new one. 409 when the agent has no working folder, 404 when the
// task has no agent. DELETE closes the card's shell (404 when none is open);
// the card's agents are left running. Only the operator calls it: the
// Reeve never may.
func (s *Server) operatorShellHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.shells == nil {
			s.writeError(w, http.StatusServiceUnavailable, "shells are not available here")
			return
		}
		id := r.PathValue("task_id")
		if id == "" || strings.ContainsAny(id, "/\\:.") {
			s.writeError(w, http.StatusBadRequest, "bad agent id")
			return
		}
		switch r.Method {
		case http.MethodPost:
			s.openShell(w, r, id)
		case http.MethodDelete:
			s.closeShell(w, r.Context(), id)
		default:
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	}
}

// killsShell says whether a kill names the operator's shell, which is
// closed, not killed as an agent is.
func killsShell(agentID, slot string) bool {
	return slot == service.SlotShell || service.IsOperatorShell(agentID)
}

// closeShell ends the card's shell for the shell route and for kill.
func (s *Server) closeShell(w http.ResponseWriter, ctx context.Context, id string) {
	if s.shells == nil {
		s.writeError(w, http.StatusServiceUnavailable, "shells are not available here")
		return
	}
	if err := s.shells.Close(ctx, id); err != nil {
		s.writeError(w, shellErrorStatus(err), err.Error())
		return
	}
	s.hub.Broadcast(WSMessage{Type: MsgAgentsChanged})
	s.writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) openShell(w http.ResponseWriter, r *http.Request, id string) {
	var req struct {
		Cols int `json:"cols"`
		Rows int `json:"rows"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		s.writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.Cols < 0 || req.Rows < 0 || req.Cols > maxTerminalDim || req.Rows > maxTerminalDim {
		s.writeError(w, http.StatusBadRequest, "cols and rows are out of range")
		return
	}
	shell, existing, err := s.shells.Open(r.Context(), id, req.Cols, req.Rows)
	if err != nil {
		s.writeError(w, shellErrorStatus(err), err.Error())
		return
	}
	if !existing {
		s.hub.Broadcast(WSMessage{Type: MsgAgentsChanged})
	}
	s.watchShell(shell.TmuxSession)
	s.writeJSON(w, http.StatusOK, map[string]any{
		"agent_id": shell.AgentID, "task_id": shell.TaskID, "tmux_session": shell.TmuxSession,
		"working_dir": shell.WorkingDir, "existing": existing,
	})
}

// shellErrorStatuses are the statuses of the shells' refusals; any other
// error is a 500.
var shellErrorStatuses = []struct {
	err    error
	status int
}{
	{service.ErrShellNoFolder, http.StatusConflict},
	{service.ErrShellNoAgent, http.StatusNotFound},
	{service.ErrShellNotOpen, http.StatusNotFound},
}

func shellErrorStatus(err error) int {
	for _, known := range shellErrorStatuses {
		if errors.Is(err, known.err) {
			return known.status
		}
	}
	return http.StatusInternalServerError
}

// watchShell tells the agent lists when a shell's tmux session ends, which is
// how a shell the operator exited leaves them. One watch per session.
func (s *Server) watchShell(name string) {
	if s.tmux == nil {
		return
	}
	if _, watched := s.shellWatches.LoadOrStore(name, struct{}{}); watched {
		return
	}
	go func() {
		defer s.shellWatches.Delete(name)
		ticker := time.NewTicker(shellWatchInterval)
		defer ticker.Stop()
		failures := 0
		for range ticker.C {
			alive, err := s.tmux.IsAlive(name)
			if err != nil {
				failures++
				log.Printf("shell %s: checking it is open: %v", name, err)
			} else {
				failures = 0
			}
			// tmux that keeps failing (its server gone, Legato stopping) ends
			// the watch: the lists read tmux again, and opening it again
			// watches it again.
			if (err == nil && !alive) || failures >= shellWatchFailures {
				s.hub.Broadcast(WSMessage{Type: MsgAgentsChanged})
				return
			}
		}
	}()
}

// shellResponses are the open shells as agent rows: each in its card's
// shell slot, with the terminal mark, never one that needs the operator.
func (s *Server) shellResponses(ctx context.Context) []AgentResponse {
	if s.shells == nil {
		return nil
	}
	shells, err := s.shells.List(ctx)
	if err != nil {
		log.Printf("listing the operator's shells: %v", err)
		return nil
	}
	out := make([]AgentResponse, 0, len(shells))
	for _, shell := range shells {
		s.watchShell(shell.TmuxSession)
		title := shell.Title
		if title == "" {
			title = shell.TaskID
		}
		command := shell.Command
		if command == "" {
			command = "shell"
		}
		out = append(out, AgentResponse{
			TaskID: shell.AgentID, CardTaskID: shell.TaskID, AttributionTaskID: shell.TaskID, Slot: service.SlotShell,
			Title: title, TmuxSession: shell.TmuxSession, Command: command, AgentKind: "shell", Status: "running",
			WorkingDir: shell.WorkingDir,
		})
	}
	return out
}

// listsShells says whether an agents request lists the shells too: only
// the agents page's whole list asks (shells=1). Everything else that reads
// the list (the Stream Deck, the palette, the glasses) counts agents in it.
func listsShells(r *http.Request) bool {
	q := r.URL.Query()
	return q.Get("shells") == "1" && q.Get("task") == "" && q.Get("status") == "" && q.Get("workspace") == "" && q.Get("view") == ""
}
