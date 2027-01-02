package cli_test

import (
	"encoding/json"
	"fmt"
	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/store"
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
