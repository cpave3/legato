package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/service"
)

// Use the same admission checks, saved conversation and sandbox as the picker.
func runAgentStartContract(args []string) int {
	const command = "agent.start"
	p, err := parseCommandArgs(args, commandFlagSpecs("agent", "start"))
	jsonMode := p.Present["json"]
	if err != nil {
		return renderCommandError(command, err, jsonMode)
	}
	kind := strings.TrimSpace(p.Values["agent-kind"])
	policy := p.Values["session-policy"]
	if len(p.Positionals) != 1 || kind == "" || bareAdapters()[kind] == nil || (policy != "" && policy != "new" && policy != "resume") {
		return renderCommandError(command, usageError("usage", "usage: legato agent start <task-id> --agent-kind <tool> [--model <model>] [--session-policy new|resume]"), jsonMode)
	}
	if inAgentSession() || sandboxed() {
		return renderCommandError(command, &commandError{Code: "host_only", Message: "Start an agent from the operator's terminal.", Exit: exitForbidden}, jsonMode)
	}
	cfg, loadErr := config.Load()
	if loadErr != nil {
		return renderCommandError(command, &commandError{Code: "config_invalid", Message: loadErr.Error(), Exit: exitEnvironment}, jsonMode)
	}
	task := p.Positionals[0]
	if refusal := startTaskAgent(context.Background(), localAPI(cfg), task, kind, p.Values["model"], policy); refusal != nil {
		return renderCommandError(command, refusal, jsonMode)
	}
	return writeCommandSuccess(command, map[string]string{"task_id": task, "agent_kind": kind}, fmt.Sprintf("Accepted %s for %s.", kind, task), jsonMode)
}

func startTaskAgent(ctx context.Context, call service.CallRunner, id, kind, model, policy string) *commandError {
	if strings.TrimSpace(id) == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\") {
		return usageError("task_id", "invalid task ID")
	}
	body, _ := json.Marshal(map[string]string{"agent_kind": kind, "model": model, "session_policy": policy})
	status, text, err := call(ctx, http.MethodPost, "/api/tasks/"+url.PathEscape(id)+"/agent", body)
	if err != nil {
		return &commandError{Code: "legato_unreachable", Message: err.Error(), Exit: exitEnvironment}
	}
	if status >= 300 {
		return &commandError{Code: "start_refused", Message: strings.TrimSpace(text), Exit: exitForbidden}
	}
	return nil
}
