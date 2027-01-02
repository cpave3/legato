package cli_test

import (
	"encoding/json"
	"fmt"
	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReeveLargeRound(t *testing.T) {
	t.Parallel()
	db := newTestStore(t)
	task, ex := seedReeve(t, db)
	client := connectMCP(t, cli.MCPOptions{Store: db, TaskID: task, ExecutionID: ex, Reeve: &cli.MCPReeve{}})
	var steps []store.WorkflowStep
	for i := 1; i <= 25; i++ {
		steps = append(steps, store.WorkflowStep{RunID: "wr-demo", Path: fmt.Sprintf("round/2/tickets/%d/review", i), StepID: "review", StepOrder: i, Status: "completed", OutputsJSON: fmt.Sprintf(`{"findings":"result-%d","private":"%s"}`, i, strings.Repeat("hidden", 2000))})
	}
	steps[24].Status = "pending"
	ctx := t.Context()
	if err := db.CreateWorkflowRun(ctx, store.WorkflowRun{ID: "wr-demo", WorkflowName: "refine", Status: "running", CurrentStepID: steps[24].Path, DefinitionJSON: `{"prompt":"hidden"}`}, steps); err != nil {
		t.Fatal(err)
	}
	if err := db.StartWorkflowStepAttempt(ctx, store.WorkflowStepAttempt{RunID: "wr-demo", ID: "wa-last", Path: steps[24].Path, StepID: "review", AttemptNumber: 1, Status: "running"}, "{}"); err != nil {
		t.Fatal(err)
	}
	view, _ := db.GetWorkflowRun(ctx, "wr-demo")
	raw, _ := json.Marshal(view)
	if len(raw) <= 256<<10 || json.Valid(raw[:256<<10]) {
		t.Fatal("fixture must exceed API limit")
	}
	args := map[string]any{"run_id": "wr-demo"}
	got := mcpText(callMCP(t, client, "workflow_run", args))
	if !json.Valid([]byte(got)) || len(got) > 32000 || strings.Contains(got, "hidden") || strings.Contains(got, "result-") || !strings.Contains(got, "wa-last") {
		t.Fatal(got)
	}
	args["path"] = steps[22].Path
	args["output"] = "findings"
	got = mcpText(callMCP(t, client, "workflow_run", args))
	if !strings.Contains(got, "result-23") || strings.Contains(got, "hidden") || strings.Contains(got, "result-22") {
		t.Fatal(got)
	}
}

func TestReeveManageWorkflow(t *testing.T) {
	t.Parallel()
	db := newTestStore(t)
	task, ex := seedReeve(t, db)
	sets := &fakeChangeSets{}
	yaml := strings.Replace(reeveDraft, "steps:", "inputs:\n  count: {type: integer, required: true}\nsteps:", 1)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/workflows/standup/file" || r.Header.Get("Authorization") != "Bearer lgr_test" {
			t.Errorf("unexpected request %s", r.URL)
		}
		json.NewEncoder(w).Encode(map[string]any{"yaml": yaml, "editable": true, "digest": "v1"})
	}))
	defer api.Close()
	client := connectMCP(t, cli.MCPOptions{Store: db, TaskID: task, ExecutionID: ex, Reeve: &cli.MCPReeve{APIBase: api.URL, ChangeSets: sets}})
	for _, a := range []map[string]any{
		{"action": "save", "reason": "test", "name": "standup", "digest": "v0", "yaml": yaml},
		{"action": "start", "reason": "test", "name": "standup", "inputs": map[string]any{"count": true}},
		{"action": "read", "name": "standup", "yaml": "ignored"},
	} {
		if !callMCP(t, client, "workflow_manage", a).IsError || len(sets.calls) > 0 {
			t.Fatal(a)
		}
	}
	got := callMCP(t, client, "workflow_manage", map[string]any{"action": "start", "reason": "test", "name": "standup", "inputs": map[string]any{"count": 3}})
	if got.IsError || len(sets.calls) != 1 || sets.calls[0].Path != "/api/workflows/standup/runs" || !strings.Contains(string(sets.calls[0].Body), `"count":"3"`) {
		t.Fatal(mcpText(got))
	}
}

func TestReeveInspectsAndAddressesAgent(t *testing.T) {
	t.Parallel()
	db := newTestStore(t)
	task, ex := seedReeve(t, db)
	target := seedMCPAgent(t, db, "review")
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"id":"demo","status":"running","model":{"modelId":"demo-model"},"messages":[{"role":"assistant","content":"token=secret123"}],"toolCalls":[{"name":"Bash","args":{"command":"go test"}}],"pendingQuestions":[{"requestId":"q","questions":[{"question":"Which ticket?"}]}]}`)
	}))
	defer api.Close()
	if err := db.UpdateChimeraDiscovery(t.Context(), "review", "demo", api.URL); err != nil {
		t.Fatal(err)
	}
	sets := &fakeChangeSets{}
	client := connectMCP(t, cli.MCPOptions{Store: db, TaskID: task, ExecutionID: ex, Reeve: &cli.MCPReeve{ChangeSets: sets}})
	got := mcpText(callMCP(t, client, "agent_inspect", map[string]any{"task_id": "review"}))
	for _, want := range []string{"Which ticket?", "go test", "demo-model", target, "operator_decision"} {
		if !strings.Contains(got, want) || strings.Contains(got, "secret123") {
			t.Fatal(got)
		}
	}
	args := map[string]any{"task_id": "review", "execution_id": target, "content": "continue", "reason": "retry"}
	args["slot"] = "missing"
	if !callMCP(t, client, "agent_message", args).IsError || len(sets.calls) != 0 {
		t.Fatal("fell back to main")
	}
	args["slot"] = "main"
	if res := callMCP(t, client, "agent_message", args); res.IsError || len(sets.calls) != 1 || !strings.Contains(string(sets.calls[0].Body), target) {
		t.Fatal(mcpText(res))
	}
}

func TestNativeCodexAutomaticReviewDoesNotAskOperator(t *testing.T) {
	t.Parallel()
	db := newTestStore(t)
	seedTask(t, db, "auto", "Doing")
	ctx := t.Context()
	if err := db.InsertAgentSession(ctx, store.AgentSession{TaskID: "auto", TmuxSession: "auto", AgentKind: "codex", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	ex := linkTestExecution(t, db, "auto")
	if err := db.UpdateChimeraDiscovery(ctx, "auto", "demo", "http://localhost"); err != nil {
		t.Fatal(err)
	}
	for _, activity := range []string{"working", "waiting", "working", "waiting"} {
		if err := cli.AgentState(db, cli.AgentStateReport{ExecutionID: ex, TaskID: "auto", Activity: activity}, nil, nil); err != nil {
			t.Fatal(err)
		}
		s, _ := db.GetAgentSessionByTaskID(ctx, "auto")
		if s.Activity != "working" {
			t.Fatalf("automatic review promoted to %q", s.Activity)
		}
	}
}

func TestReeveRefinementOnlyProposesTicketWrite(t *testing.T) {
	t.Parallel()
	db := newTestStore(t)
	task, ex := seedReeve(t, db)
	sets := &fakeChangeSets{out: &service.ChangeSetOutcome{ID: "cs-denied", State: "denied"}}
	client := connectMCP(t, cli.MCPOptions{Store: db, TaskID: task, ExecutionID: ex, Reeve: &cli.MCPReeve{ChangeSets: sets}})
	args := map[string]any{"provider": "burnlite", "project": "DEM", "key": "DEM-2", "action": "update", "description": "refined", "holder": "review", "reason": "refine", "request_id": "r1"}
	if !callMCP(t, client, "ticket_manage", args).IsError || len(sets.calls) != 0 {
		t.Fatal("unguarded edit")
	}
	args["expected_revision"] = 0
	res := callMCP(t, client, "ticket_manage", args)
	if res.IsError || !strings.Contains(mcpText(res), "denied") || len(sets.calls) != 1 || sets.calls[0].Path != "/api/reeve/tickets/write" {
		t.Fatal(mcpText(res))
	}
}

func TestReeveUsageBroker(t *testing.T) {
	t.Parallel()
	db := newTestStore(t)
	task, ex := seedReeve(t, db)
	ctx := t.Context()
	const token = "lgb_demo"
	if err := db.SetExecutionBrokerToken(ctx, ex, service.HashBrokerToken(token)); err != nil {
		t.Fatal(err)
	}
	_, ordinary := brokerSession(t, db, "ordinary")
	ops := cli.MCPBrokerOps(func(cli.BrokerCaller) cli.MCPOptions {
		return cli.MCPOptions{Store: db, Reeve: &cli.MCPReeve{ChangeSets: &fakeChangeSets{}}}
	})
	h := cli.NewBrokerHandler(db, cli.BrokerDeps{Ops: ops})
	names := []string{"workflow_run", "agent_inspect", "agent_message", "workflow_manage", "ticket_manage", "usage_report", "workflow_watch"}
	for _, auth := range []string{ordinary, token, "lgb_resumed"} {
		if auth == "lgb_resumed" {
			if err := db.SetReeveSessionState(ctx, task, store.ReeveEnded); err != nil {
				t.Fatal(err)
			}
			if err := db.ResumeReeveSession(ctx, store.ReeveSession{TaskID: task, APIToken: "lgr_resume", APITokenHash: "resume"}); err != nil {
				t.Fatal(err)
			}
			if err := db.SetExecutionBrokerToken(ctx, ex, service.HashBrokerToken(auth)); err != nil {
				t.Fatal(err)
			}
		}
		list, err := call(h, auth, "mcp.list", nil)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(list)
		for _, name := range names {
			if strings.Contains(string(raw), `"Name":"`+name+`"`) != (auth != ordinary) {
				t.Fatalf("incorrect listing of %s", name)
			}
			args := map[string]any{}
			if name == "workflow_watch" {
				args["action"] = "list"
			}
			got, err := call(h, auth, "mcp.call", map[string]any{"name": name, "arguments": args})
			if auth == ordinary {
				if code(err) != "unknown_tool" {
					t.Fatal(name, err)
				}
				continue
			}
			if err != nil {
				t.Fatal(name, err)
			}
			result, _ := json.Marshal(got)
			if name == "usage_report" && !strings.Contains(string(result), "coverage") {
				t.Fatal(string(result))
			}
			if name == "workflow_watch" && !strings.Contains(string(result), "subscriptions") {
				t.Fatal(string(result))
			}
		}
	}
}

func TestReeveSupervisionGuidanceMatchesShippedTools(t *testing.T) {
	t.Parallel()
	db := newTestStore(t)
	task, ex := seedReeve(t, db)
	client := connectMCP(t, cli.MCPOptions{Store: db, TaskID: task, ExecutionID: ex, Reeve: &cli.MCPReeve{ChangeSets: &fakeChangeSets{}}})
	names := reeveToolNames(t, client)
	manual := mcpText(callMCP(t, client, "docs", map[string]any{"action": "read", "path": "using/reeve"}))
	for _, name := range []string{"workflow_run", "agent_inspect", "agent_message", "workflow_manage", "ticket_manage", "usage_report", "workflow_watch"} {
		if !names[name] || !strings.Contains(service.ReeveRolePrompt, name) || !strings.Contains(service.ReeveResumeMessage("snapshot"), name) || !strings.Contains(manual, name) {
			t.Errorf("missing %s", name)
		}
	}
}

func TestReeveSupervisionProtectsSecrets(t *testing.T) {
	t.Parallel()
	for _, value := range []string{`Authorization: Bearer hidden`, `password: "two hidden words"`, `--api-key hidden`, `{"secret":"two hidden words"}`} {
		if strings.Contains(service.RedactReeveText(value), "hidden") {
			t.Errorf("exposed credential in %q", value)
		}
	}
	if got := service.RedactReeveText("task-123"); got != "task-123" {
		t.Errorf("corrupted task address %s", got)
	}
	db := newTestStore(t)
	task, ex := seedReeve(t, db)
	sets := &fakeChangeSets{}
	yaml := strings.Replace(reeveDraft, "steps:", "inputs:\n  passphrase: {type: string, secret: true, default: hidden}\nsteps:", 1)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"yaml": yaml, "editable": true, "digest": "v1"})
	}))
	defer api.Close()
	client := connectMCP(t, cli.MCPOptions{Store: db, TaskID: task, ExecutionID: ex, Reeve: &cli.MCPReeve{APIBase: api.URL, ChangeSets: sets}})
	read := callMCP(t, client, "workflow_manage", map[string]any{"action": "read", "name": "standup"})
	encoded, _ := json.Marshal(read)
	if read.IsError || strings.Contains(string(encoded), "hidden") || !strings.Contains(string(encoded), "passphrase") {
		t.Errorf("unexpected secret input projection %s", encoded)
	}
	start := callMCP(t, client, "workflow_manage", map[string]any{"action": "start", "name": "standup", "reason": "demo", "inputs": map[string]any{"passphrase": "hidden"}})
	if !start.IsError || len(sets.calls) > 0 {
		t.Error("stored secret input in approval")
	}
}
