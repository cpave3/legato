package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// resumeLegato answers the routes legato agent resume calls, as a running
// Legato would for a task whose agent is running, interrupted or stopped.
type resumeLegato struct {
	state string // running, interrupted or stopped
	// refuse, when set, is the status and error the move gets.
	refuseStatus int
	refuse       string
	calls        []string
	bodies       []map[string]any
}

func (f *resumeLegato) call(_ context.Context, method, path string, body []byte) (int, string, error) {
	f.calls = append(f.calls, method+" "+path)
	var got map[string]any
	_ = json.Unmarshal(body, &got)
	f.bodies = append(f.bodies, got)
	answer := func(route string, ok string) (int, string, error) {
		if f.state != route {
			if route == "stopped" {
				return http.StatusNotFound, "task not found\n", nil
			}
			return http.StatusNotFound, `{"error":"no agent"}`, nil
		}
		if f.refuse != "" {
			return f.refuseStatus, `{"error":` + strings.TrimSpace(mustJSON(f.refuse)) + `}`, nil
		}
		return http.StatusOK, ok, nil
	}
	switch path {
	case "/api/agents/T-1/restart":
		return answer("running", `{"restarted":true,"account":"spare","account_label":"Spare"}`)
	case "/api/agents/T-1/resume":
		return answer("interrupted", `{"resumed":true}`)
	case "/api/tasks/T-1/agent":
		return answer("stopped", `{"created":true}`)
	}
	return http.StatusNotFound, "", nil
}

func mustJSON(v any) string {
	out, _ := json.Marshal(v)
	return string(out)
}

func TestAgentResumeMovesTheAgentWhereverItStands(t *testing.T) {
	t.Parallel()
	for state, route := range map[string]string{"running": "POST /api/agents/T-1/restart", "interrupted": "POST /api/agents/T-1/resume", "stopped": "POST /api/tasks/T-1/agent"} {
		legato := &resumeLegato{state: state}
		result, err := resumeOnAccount(context.Background(), legato.call, "T-1", "spare")
		if err != nil {
			t.Fatalf("%s: %v", state, err)
		}
		if last := legato.calls[len(legato.calls)-1]; last != route {
			t.Fatalf("%s: calls = %q, want it to end at %s", state, legato.calls, route)
		}
		if result.Agent != state || result.Account != "spare" {
			t.Fatalf("%s: result = %+v", state, result)
		}
		body := legato.bodies[len(legato.bodies)-1]
		if body["account"] != "spare" {
			t.Fatalf("%s: body = %v", state, body)
		}
		if state == "stopped" && body["session_policy"] != "resume" {
			t.Fatalf("a stopped agent's move must ask to resume: %v", body)
		}
	}
}

func TestAgentResumeSaysWhyItWasRefused(t *testing.T) {
	t.Parallel()
	cases := map[int]int{http.StatusBadRequest: exitUsage, http.StatusConflict: exitForbidden, http.StatusInternalServerError: exitInternal}
	for status, exit := range cases {
		legato := &resumeLegato{state: "running", refuseStatus: status, refuse: "the conversation is already on Claude account Spare"}
		_, err := resumeOnAccount(context.Background(), legato.call, "T-1", "spare")
		if err == nil || err.Exit != exit || !strings.Contains(err.Message, "already on Claude account Spare") {
			t.Fatalf("status %d: %+v, want exit %d with the reason", status, err, exit)
		}
		if len(legato.calls) != 1 {
			t.Fatalf("status %d: a refusal went on to %q", status, legato.calls)
		}
	}
	legato := &resumeLegato{state: "none"}
	if _, err := resumeOnAccount(context.Background(), legato.call, "T-1", "spare"); err == nil || err.Exit != exitNotFound {
		t.Fatalf("no such task: %+v", err)
	}
}

// An agent moving itself would stop its own process mid-turn.
func TestAgentResumeIsRefusedInAnAgentSession(t *testing.T) {
	t.Setenv("LEGATO_TASK_ID", "T-9")
	stderr, code := captureStderrWithCode(t, func() int { return runAgentResumeContract([]string{"T-1", "--account", "spare"}) })
	if code != exitForbidden || !strings.Contains(stderr, "operator") {
		t.Fatalf("code %d, %q", code, stderr)
	}
}

func TestAgentResumeNeedsAnAccount(t *testing.T) {
	stderr, code := captureStderrWithCode(t, func() int { return runAgentResumeContract([]string{"T-1"}) })
	if code != exitUsage || !strings.Contains(stderr, "--account") {
		t.Fatalf("code %d, %q", code, stderr)
	}
}
