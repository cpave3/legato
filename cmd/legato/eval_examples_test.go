package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

// exampleEvals are the evals shipped in examples/evals (LEG-935): the
// health check's live eval and the four pure evals the site's evals page
// shows as worked examples.
var exampleEvals = []string{"clean-ui-gate", "follows-instructions", "prod-errors", "uses-design-tool", "uses-knowledge"}

// exampleInstance is a Legato whose own (XDG) folder holds examples/evals
// as the evals folder and the stand-in autopilot-prod-errors workflow, with
// the usage profile the prod-errors variant names.
func exampleInstance(t *testing.T) string {
	t.Helper()
	examples, err := filepath.Abs(filepath.Join("..", "..", "examples"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, folder := range []string{"evals", "workflows"} {
		if err := os.CopyFS(filepath.Join(dir, folder), os.DirFS(filepath.Join(examples, folder))); err != nil {
			t.Fatal(err)
		}
	}
	dbPath := filepath.Join(dir, "legato.db")
	cfg := "db:\n  path: " + dbPath + "\ndata_dir: " + filepath.Join(dir, "data") + "\n" +
		"usage:\n  profiles:\n    - { name: Fallback, agent: chimera }\n"
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LEGATO_CONFIG", filepath.Join(dir, "config.yaml"))
	t.Chdir(dir)
	storetest.CopyTo(t, dbPath)
	return dir
}

// AC: legato eval validate passes for all five shipped evals, with no
// error and no warning, so the examples stay valid as the engine changes.
func TestTheExampleEvalsValidate(t *testing.T) {
	exampleInstance(t)
	var code int
	out := captureStdout(t, func() int {
		code = runCLI([]string{"eval", "validate", "--json"})
		return code
	})
	var got struct {
		OK   bool `json:"ok"`
		Data struct {
			Evals []service.EvalSummary `json:"evals"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || !got.OK || code != 0 {
		t.Fatalf("validate exited %d: %s (%v)", code, out, err)
	}
	var names []string
	for _, e := range got.Data.Evals {
		names = append(names, e.Name)
		if !e.Valid || len(e.Errors) > 0 || len(e.Warnings) > 0 {
			t.Errorf("%s: valid %v, errors %+v, warnings %+v", e.Name, e.Valid, e.Errors, e.Warnings)
		}
	}
	if strings.Join(names, ",") != strings.Join(exampleEvals, ",") {
		t.Fatalf("evals = %v, want %v", names, exampleEvals)
	}
}

// AC: the prod-errors eval re-scores seeded runs of its subject: the check
// scorers score them, the model scorers wait for a judge (LEG-932), and a
// scorer whose reference was never snapshotted is unknown, never a fail.
func TestTheProdErrorsExampleRescoresSeededRuns(t *testing.T) {
	dir := exampleInstance(t)
	db, err := store.New(filepath.Join(dir, "legato.db"))
	if err != nil {
		t.Fatal(err)
	}
	good := `{"issues": [{"key": "SqlException/GET Notes", "title": "Timeouts reading notes", "count": 42, "severity": "high", "ticket": "AG-12", "match": "exact"}], "summary": "*Production errors* 1 issue"}`
	bad := `{"issues": [{"key": "SqlException/GET Notes", "title": "Timeouts reading notes", "count": 42, "match": "exact"}], "summary": "1 issue"}`
	for id, outputs := range map[string]string{"run-good": good, "run-bad": bad} {
		var summary struct {
			Summary string `json:"summary"`
		}
		if err := json.Unmarshal([]byte(outputs), &summary); err != nil {
			t.Fatal(err)
		}
		post, _ := json.Marshal(map[string]string{"bot": "slack", "text": summary.Summary})
		seedProdErrorsRun(t, db, id, outputs, string(post))
	}
	db.Close()

	if code := runCLI([]string{"eval", "score", "prod-errors", "--since", "2026-11-01", "--until", "2026-11-30"}); code != 0 {
		t.Fatalf("score exited %d", code)
	}
	db, err = store.New(filepath.Join(dir, "legato.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.DB().Query(`SELECT run_id, scorer_name, status, COALESCE(pass, -1), reason FROM eval_scores WHERE superseded_at_ms IS NULL`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]string{}
	for rows.Next() {
		var run, scorer, status, reason string
		var pass int
		if err := rows.Scan(&run, &scorer, &status, &pass, &reason); err != nil {
			t.Fatal(err)
		}
		got[run+" "+scorer] = status
		if status == "scored" {
			got[run+" "+scorer] += map[int]string{0: " fail", 1: " pass", -1: ""}[pass]
		} else {
			got[run+" "+scorer] += " " + reason
		}
	}
	for key, want := range map[string]string{
		"run-good issues-valid": "scored pass",
		"run-bad issues-valid":  "scored fail",
		"run-good post-format":  "scored pass",
		"run-bad post-format":   "scored fail",
		"run-good recall":       "pending awaiting_model",
		"run-good jira-match":   "pending awaiting_model",
		"run-good consistency":  "unknown reference.ledger: no_reference_snapshot",
		"run-good used-stages":  "unknown trace.tool_calls.by_name.legato/report_stage: not_applicable",
		"run-good operator":     "pending awaiting_human",
	} {
		if !strings.HasPrefix(got[key], want) {
			t.Errorf("%s = %q, want %q", key, got[key], want)
		}
	}
	if t.Failed() {
		t.Logf("scores: %v", got)
	}
}

// seedProdErrorsRun records a succeeded run of the stand-in
// autopilot-prod-errors that ended on 2026-11-15, each step with one
// succeeded attempt: check-errors gave outputs, then post sent post.
func seedProdErrorsRun(t *testing.T, db *store.Store, id, outputs, post string) {
	t.Helper()
	ctx := context.Background()
	steps := []store.WorkflowStep{
		{RunID: id, Path: "check-errors", StepID: "check-errors", Title: "Check", ExecutorType: "agent.run", DefinitionJSON: "{}", ResolvedInputsJSON: "{}", OutputsJSON: outputs, Status: "succeeded"},
		{RunID: id, Path: "post", StepID: "post", StepOrder: 1, Title: "Post", ExecutorType: "chat.message.send", DefinitionJSON: "{}", ResolvedInputsJSON: post, OutputsJSON: `{"message_id": "1"}`, Status: "succeeded"},
	}
	if err := db.CreateWorkflowRun(ctx, store.WorkflowRun{ID: id, WorkflowName: "autopilot-prod-errors", WorkflowTitle: "Production errors", DefinitionJSON: "{}", InputsJSON: "{}", OutputsJSON: "{}", Status: "succeeded"}, steps); err != nil {
		t.Fatal(err)
	}
	for _, step := range steps {
		if _, err := db.DB().Exec(`INSERT INTO workflow_step_attempts (id, run_id, path, step_id, attempt_number, executor_type, status, outputs_json, started_at, ended_at)
			VALUES (?, ?, ?, ?, 1, ?, 'succeeded', ?, '2026-11-15 08:30:00', '2026-11-15 08:40:00')`, id+"-"+step.Path, id, step.Path, step.StepID, step.ExecutorType, step.OutputsJSON); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.DB().Exec(`UPDATE workflow_steps SET latest_attempt = 1 WHERE run_id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.DB().Exec(`UPDATE workflow_runs SET status = 'succeeded', completed_at = '2026-11-15 08:40:00' WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
}
