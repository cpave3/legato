package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/service"
)

// agentResumeResult is what legato agent resume did: where the agent stood
// (running, interrupted or stopped) and the account it now runs on.
type agentResumeResult struct {
	TaskID       string `json:"task_id"`
	Agent        string `json:"agent"`
	Account      string `json:"account"`
	AccountLabel string `json:"account_label,omitempty"`
}

// runAgentResumeContract is legato agent resume <task-id> --account
// <name|default>: the task's Claude Code conversation moves to another
// Claude account and resumes there (LEG-761). It asks the running Legato,
// as its web UI does, so the agent service that holds the agent does the
// move. Host only: an agent moving itself would stop its own process
// mid-turn.
func runAgentResumeContract(args []string) int {
	const command = "agent.resume"
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("agent", "resume"))
	jsonMode := parsed.Present["json"]
	if parseErr != nil {
		return renderCommandError(command, parseErr, jsonMode)
	}
	if len(parsed.Positionals) != 1 || strings.TrimSpace(parsed.Positionals[0]) == "" {
		return renderCommandError(command, usageError("missing_argument", "agent resume requires a task ID"), jsonMode)
	}
	account := strings.TrimSpace(parsed.Values["account"])
	if account == "" {
		return renderCommandError(command, usageError("missing_argument", "agent resume requires --account <name|default>: the Claude account to move the conversation to"), jsonMode)
	}
	if inAgentSession() {
		return renderCommandError(command, &commandError{Code: "agent_in_session", Message: "agent resume is the operator's: an agent cannot move a conversation to another account from inside a session", Exit: exitForbidden}, jsonMode)
	}
	cfg, err := config.Load()
	if err != nil {
		return renderCommandError(command, &commandError{Code: "config_invalid", Message: err.Error(), Exit: exitEnvironment}, jsonMode)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	taskID := strings.TrimSpace(parsed.Positionals[0])
	result, cmdErr := resumeOnAccount(ctx, localAPIWithin(cfg, 64<<10, 3*time.Minute), taskID, account)
	if cmdErr != nil {
		return renderCommandError(command, cmdErr, jsonMode)
	}
	label := result.AccountLabel
	if label == "" {
		label = result.Account
	}
	return writeCommandSuccess(command, result, fmt.Sprintf("%s resumed on Claude account %s. Its first turn there rereads the whole conversation without the cache.", taskID, label), jsonMode)
}

// resumeOnAccount moves a task's conversation to account through the
// running Legato's API: a running agent is restarted on it, an interrupted
// one resumed on it, and a stopped one resumed on it from its saved
// conversation. Each route answers 404 when the agent is not in that
// state, and the next is tried; any other refusal is the answer.
func resumeOnAccount(ctx context.Context, call service.CallRunner, taskID, account string) (agentResumeResult, *commandError) {
	result := agentResumeResult{TaskID: taskID, Account: account}
	id := url.PathEscape(taskID)
	routes := []struct {
		agent, path string
		body        map[string]any
	}{
		{"running", "/api/agents/" + id + "/restart", map[string]any{"account": account}},
		{"interrupted", "/api/agents/" + id + "/resume", map[string]any{"account": account}},
		{"stopped", "/api/tasks/" + id + "/agent", map[string]any{"agent_kind": "claude-code", "account": account, "session_policy": "resume"}},
	}
	for _, route := range routes {
		body, _ := json.Marshal(route.body)
		status, answer, err := call(ctx, http.MethodPost, route.path, body)
		if err != nil {
			return result, &commandError{Code: "legato_unreachable", Message: "the running Legato did not answer (is it running?): " + err.Error(), Exit: exitEnvironment}
		}
		if status == http.StatusNotFound {
			continue
		}
		if status >= 300 {
			return result, resumeRefusal(status, answer)
		}
		result.Agent = route.agent
		var named struct {
			AccountLabel string `json:"account_label"`
		}
		if json.Unmarshal([]byte(answer), &named) == nil {
			result.AccountLabel = named.AccountLabel
		}
		return result, nil
	}
	return result, &commandError{Code: "task_not_found", Message: taskID + " has no agent or saved conversation to resume", Exit: exitNotFound}
}

// resumeRefusal is a route's refusal as the command's error, in the
// server's words.
func resumeRefusal(status int, answer string) *commandError {
	reason := strings.TrimSpace(answer)
	var body struct {
		Error string `json:"error"`
	}
	if json.Unmarshal([]byte(answer), &body) == nil && body.Error != "" {
		reason = body.Error
	}
	switch status {
	case http.StatusBadRequest:
		return &commandError{Code: "invalid_account", Message: reason, Exit: exitUsage}
	case http.StatusConflict, http.StatusForbidden:
		return &commandError{Code: "not_resumable", Message: reason, Exit: exitForbidden}
	case http.StatusUnauthorized:
		return &commandError{Code: "unauthorized", Message: "the running Legato refused this machine's web token: " + reason, Exit: exitEnvironment}
	default:
		return &commandError{Code: "resume_failed", Message: reason, Exit: exitInternal}
	}
}
