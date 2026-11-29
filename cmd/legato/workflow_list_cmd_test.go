package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// workflowListInstance is an instance with one workflow file, triage, run
// twice.
func workflowListInstance(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "legato.db")
	cfgPath := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfgPath, []byte("db:\n  path: "+dbPath+"\ndata_dir: "+filepath.Join(dir, "data")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "workflows"), 0o755); err != nil {
		t.Fatal(err)
	}
	triage := "schema_version: 2\nname: triage\ntitle: Triage\ndescription: When a new card needs looking into, note what it needs.\ninputs:\n  task: {type: task, required: true}\nsteps:\n  - {id: note, title: Note, type: task.note, with: {task: \"${{ workflow.inputs.task }}\", body: hi}}\n"
	if err := os.WriteFile(filepath.Join(dir, "workflows", "triage.workflow.yaml"), []byte(triage), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LEGATO_CONFIG", cfgPath)
	t.Chdir(dir)
	db, err := storetest.Open(t, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"wr-1", "wr-2"} {
		run := store.WorkflowRun{ID: id, WorkflowName: "triage", WorkflowTitle: "Triage", DefinitionSource: "x", DefinitionDigest: id, DefinitionJSON: "{}", InputsJSON: "{}", Status: "succeeded", CurrentStepID: "note"}
		if err := db.CreateWorkflowRun(context.Background(), run, nil); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
}

func TestWorkflowListPrintsDescriptionsAndRuns(t *testing.T) {
	workflowListInstance(t)
	out := captureStdout(t, func() int { return runCLI([]string{"workflow", "list", "--search", "card"}) })
	if !strings.HasPrefix(out, "triage  Triage\n  When a new card needs looking into, note what it needs.\n  runs: 2 · 2 in 30 days · last ") {
		t.Fatalf("output =\n%s", out)
	}
	if strings.Contains(out, "legato-job") {
		t.Fatalf("--search card listed legato-job:\n%s", out)
	}
}

func TestWorkflowListJSONGivesEachDefinitionWithItsRuns(t *testing.T) {
	workflowListInstance(t)
	out := captureStdout(t, func() int { return runCLI([]string{"workflow", "list", "--json"}) })
	var got struct {
		Definitions []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Runs        struct {
				Total      int    `json:"total"`
				LastRunID  string `json:"last_run_id"`
				LastStatus string `json:"last_status"`
			} `json:"runs"`
		} `json:"definitions"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for _, definition := range got.Definitions {
		if definition.Name == "triage" {
			if definition.Runs.Total != 2 || definition.Runs.LastStatus != "succeeded" || definition.Description == "" {
				t.Fatalf("triage = %+v", definition)
			}
			return
		}
	}
	t.Fatalf("no triage in %s", out)
}
