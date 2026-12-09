package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// agentRestartService is the agent service as the restart route needs it.
type agentRestartService interface {
	service.AgentRestarter
	AttachedResources(ctx context.Context, taskID string) ([]string, error)
}

// agentRestartHandler serves POST /api/agents/{task_id}/restart: the running
// agent is stopped and started again with its agent tool, directory and
// resources, resuming its conversation. With {"switch_sandbox": true} it
// comes back on the other side of the sandbox, as the TUI's U does, and the
// answer says whether it is now sandboxed. With {"docker_host_network": bool}
// it comes back in a new execution whose containers may, or may not, use
// the host's network (400 where it cannot have it). With {"account": name}
// its conversation moves to that Claude account ("default" for the implicit
// one; 400 for one not configured), and the answer names it and its label.
// 409 when it cannot be (a swarm or
// a workflow runs it, or it has no conversation to resume), and it is left
// running.
func (s *Server) agentRestartHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		agents, ok := s.agents.(agentRestartService)
		if !ok {
			s.writeError(w, http.StatusServiceUnavailable, "agent service not available")
			return
		}
		var req struct {
			SwitchSandbox bool `json:"switch_sandbox"`
			// DockerHostNetwork, when given, restarts the agent with or
			// without the host network for its containers.
			DockerHostNetwork *bool `json:"docker_host_network"`
			// Account, when given, moves the agent's conversation to that
			// Claude account ("default" for the implicit one).
			Account string `json:"account"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			s.writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
		if req.SwitchSandbox && req.DockerHostNetwork != nil {
			s.writeError(w, http.StatusBadRequest, "switch the sandbox or set docker_host_network, not both")
			return
		}
		req.Account = strings.TrimSpace(req.Account)
		accountSwitcher, status, refusal := s.restartAccountSwitcher(req.Account, req.SwitchSandbox || req.DockerHostNetwork != nil)
		if refusal != "" {
			s.writeError(w, status, refusal)
			return
		}
		hostNetwork, canSetHostNetwork := s.agents.(service.DockerHostNetworkSwitcher)
		if req.DockerHostNetwork != nil && !canSetHostNetwork {
			s.writeError(w, http.StatusServiceUnavailable, "this Legato cannot change the host network for an agent's containers")
			return
		}
		switcher, canSwitch := s.agents.(service.SandboxSwitcher)
		if req.SwitchSandbox && !canSwitch {
			s.writeError(w, http.StatusServiceUnavailable, "this Legato cannot move agents in or out of the sandbox")
			return
		}
		taskID := r.PathValue("task_id")
		names, err := restartResourceNames(r.Context(), agents, taskID)
		if errors.Is(err, store.ErrNotFound) {
			s.writeError(w, http.StatusNotFound, "no agent is running for "+taskID)
			return
		}
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		resources := s.restartResources(r, names)
		answer := map[string]any{"task_id": taskID, "restarted": true}
		switch {
		case req.Account != "":
			err = accountSwitcher.RestartAgentOnAccount(r.Context(), taskID, resources, req.Account)
			answer["account"], answer["account_label"] = req.Account, s.claudeAccountLabel(req.Account)
		case req.DockerHostNetwork != nil:
			err = hostNetwork.RestartAgentSettingDockerHostNetwork(r.Context(), taskID, resources, *req.DockerHostNetwork)
			answer["docker_host_network"] = *req.DockerHostNetwork
		case req.SwitchSandbox:
			var sandboxed bool
			sandboxed, err = switcher.RestartAgentSwitchingSandbox(r.Context(), taskID, resources)
			answer["sandboxed"] = sandboxed
		default:
			err = agents.RestartAgent(r.Context(), taskID, resources)
		}
		// Told even when the restart failed: one that stopped the agent and
		// could not start it again keeps it as interrupted (LEG-1035).
		s.hub.Broadcast(WSMessage{Type: MsgAgentsChanged})
		if err != nil {
			s.writeRestartError(w, taskID, err)
			return
		}
		s.writeJSON(w, http.StatusOK, answer)
	}
}

// restartResourceNames names the resources a restart carries: those chosen
// for the agent, when the service tells them from the ones its repository
// gives (which the spawn works out again), else all it has.
func restartResourceNames(ctx context.Context, agents agentRestartService, taskID string) ([]string, error) {
	if chooser, ok := agents.(interface {
		ChosenResources(ctx context.Context, taskID string) ([]string, error)
	}); ok {
		return chooser.ChosenResources(ctx, taskID)
	}
	return agents.AttachedResources(ctx, taskID)
}

// restartResources finds the resources an agent had, by name. One removed
// since it was given is left out rather than stopping the restart.
func (s *Server) restartResources(r *http.Request, names []string) []service.Resource {
	if s.resources == nil {
		return nil
	}
	var resources []service.Resource
	for _, name := range names {
		if found, err := s.resources.Resolve(r.Context(), []string{name}); err == nil {
			resources = append(resources, found...)
		}
	}
	return resources
}

// writeRestartError answers a restart that failed: 400 for what it asked
// that cannot be, 409 for an agent that cannot be restarted (it is left
// running), 404 for none running.
func (s *Server) writeRestartError(w http.ResponseWriter, taskID string, err error) {
	switch {
	case errors.Is(err, service.ErrDockerHostNetwork), errors.Is(err, service.ErrUnknownClaudeAccount):
		s.writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, service.ErrAgentNotRestartable), errors.Is(err, service.ErrTaskResumeConflict):
		s.writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, store.ErrNotFound):
		s.writeError(w, http.StatusNotFound, "no agent is running for "+taskID)
	default:
		s.writeError(w, http.StatusInternalServerError, err.Error())
	}
}

// restartAccountSwitcher is the service that moves an agent to account,
// or the status and reason a restart that asks for it is refused: with
// another change at once, or where agents cannot be moved. Nil and no
// refusal when no account is asked for.
func (s *Server) restartAccountSwitcher(account string, otherChange bool) (service.AccountSwitcher, int, string) {
	if account == "" {
		return nil, 0, ""
	}
	if otherChange {
		return nil, http.StatusBadRequest, "move the agent to another account, or change its sandbox, not both at once"
	}
	switcher, ok := s.agents.(service.AccountSwitcher)
	if !ok {
		return nil, http.StatusServiceUnavailable, "this Legato cannot move agents to another Claude account"
	}
	return switcher, 0, ""
}

// claudeAccountLabel is how the web UI names a Claude account: its label,
// "Default" for the implicit one.
func (s *Server) claudeAccountLabel(name string) string {
	if name == "default" || name == "" {
		return "Default"
	}
	if accounts, ok := s.agents.(interface {
		ClaudeAccountChoices() []service.ClaudeAccountChoice
	}); ok {
		for _, choice := range accounts.ClaudeAccountChoices() {
			if choice.Name == name && choice.Label != "" {
				return choice.Label
			}
		}
	}
	return name
}
