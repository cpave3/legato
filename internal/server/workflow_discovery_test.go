package server

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
)

const triageFile = `schema_version: 2
name: triage
title: Triage
description: When a new card needs looking into, an agent investigates it and notes what it found.
tags: [tickets]
steps:
  - id: note
    title: Note
    type: task.note
    with: {task: "${{ workflow.inputs.task }}", body: hi}
inputs:
  task: {type: task, required: true}
`

func listedDefinitions(t *testing.T, f *filesFixture, path string) map[string]map[string]any {
	t.Helper()
	code, body := f.call(t, http.MethodGet, path, nil)
	if code != http.StatusOK {
		t.Fatalf("%d %v", code, body)
	}
	out := map[string]map[string]any{}
	for _, d := range body["definitions"].([]any) {
		definition := d.(map[string]any)
		out[definition["name"].(string)] = definition
	}
	return out
}

func TestTheWorkflowListGivesEachWorkflowsDescriptionAndRunCounts(t *testing.T) {
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, run := range []store.WorkflowRun{
		{ID: "t1", WorkflowName: "triage", Status: "succeeded"},
		{ID: "t2", WorkflowName: "triage", Status: "failed"},
		{ID: "r1", WorkflowName: "review", Status: "running"},
	} {
		run.WorkflowTitle, run.DefinitionSource, run.DefinitionDigest = run.WorkflowName, "test", run.ID
		run.DefinitionJSON, run.InputsJSON, run.CurrentStepID = `{}`, `{}`, "a"
		if err := db.CreateWorkflowRun(t.Context(), run, nil); err != nil {
			t.Fatal(err)
		}
	}
	f := newFilesFixture(t)
	f.s.SetWorkflowService(service.NewWorkflowService(db, nil), f.global, f.project)
	f.write(t, f.global, "triage.yaml", triageFile)
	f.write(t, f.global, "review.yaml", reviewFile)
	listed := listedDefinitions(t, f, "/api/workflows")

	triage := listed["triage"]
	if !strings.HasPrefix(triage["description"].(string), "When a new card") {
		t.Fatalf("triage description = %v", triage["description"])
	}
	runs := triage["runs"].(map[string]any)
	if runs["total"] != 2.0 || runs["last_30_days"] != 2.0 || runs["running"] != 0.0 || runs["last_run_id"] != "t2" || runs["last_status"] != "failed" || runs["last_run_at"] == "" {
		t.Fatalf("triage runs = %v", runs)
	}
	if runs := listed["review"]["runs"].(map[string]any); runs["total"] != 1.0 || runs["running"] != 1.0 || runs["last_status"] != "running" {
		t.Fatalf("review runs = %v", runs)
	}
	never := listed["legato-job"]["runs"].(map[string]any)
	if never["total"] != 0.0 || never["last_30_days"] != 0.0 || never["running"] != 0.0 {
		t.Fatalf("never-run legato-job runs = %v", never)
	}
	if _, has := never["last_run_at"]; has {
		t.Fatalf("never-run legato-job has a last run: %v", never)
	}
}

func TestTheWorkflowListSearchesNamesTitlesDescriptionsAndTags(t *testing.T) {
	f := newFilesFixture(t)
	f.write(t, f.global, "triage.yaml", triageFile)
	f.write(t, f.global, "review.yaml", reviewFile)
	for query, want := range map[string]string{
		"investigates":  "triage",
		"tickets":       "triage",
		"agent+job":     "legato-job",
		"REVIEW":        "review",
		"card+looking":  "triage",
		"nothing+found": "",
	} {
		listed := listedDefinitions(t, f, "/api/workflows?q="+query)
		if want == "" {
			if len(listed) != 0 {
				t.Errorf("q=%s listed %v, want nothing", query, keys(listed))
			}
			continue
		}
		if len(listed) != 1 || listed[want] == nil {
			t.Errorf("q=%s listed %v, want only %s", query, keys(listed), want)
		}
	}
}

// undescribedFile is reviewFile without its description.
var undescribedFile = reviewFile[:strings.Index(reviewFile, "description:")]

func TestTheEditorAndListWarnOfAMissingDescription(t *testing.T) {
	f := newFilesFixture(t)
	f.write(t, f.global, "review.yaml", undescribedFile)
	f.write(t, f.global, "triage.yaml", triageFile)
	listed := listedDefinitions(t, f, "/api/workflows")
	if !hasDescriptionWarning(listed["review"]["warnings"]) {
		t.Fatalf("review warnings = %v, want one about its description", listed["review"]["warnings"])
	}
	if hasDescriptionWarning(listed["triage"]["warnings"]) {
		t.Fatalf("triage warnings = %v, want none about its description", listed["triage"]["warnings"])
	}
	code, body := f.call(t, http.MethodPost, "/api/workflow-files/check", map[string]any{"yaml": undescribedFile})
	if code != http.StatusOK || !hasDescriptionWarning(body["diagnostics"]) {
		t.Fatalf("check: %d %v", code, body)
	}
}

func hasDescriptionWarning(diagnostics any) bool {
	list, _ := diagnostics.([]any)
	for _, d := range list {
		diagnostic := d.(map[string]any)
		if diagnostic["severity"] == "warning" && strings.Contains(diagnostic["message"].(string), "no description") {
			return true
		}
	}
	return false
}

func keys(m map[string]map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
