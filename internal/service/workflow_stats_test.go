package service

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/storetest"
)

func TestWorkflowStatsCountTodaysRunsAndFailuresAndGiveTheNewestRun(t *testing.T) {
	t.Parallel()
	s, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	for _, run := range []store.WorkflowRun{
		{ID: "first", Status: "failed"},
		{ID: "second", Status: "succeeded"},
	} {
		run.WorkflowName, run.WorkflowTitle, run.DefinitionSource, run.DefinitionDigest = "triage", "Triage", "test", run.ID
		run.DefinitionJSON, run.InputsJSON, run.CurrentStepID = `{}`, `{}`, "a"
		if err := s.CreateWorkflowRun(ctx, run, nil); err != nil {
			t.Fatal(err)
		}
	}
	stats, err := NewWorkflowService(s, nil).Stats(ctx, time.Now(), time.Local, 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(stats.Days) != 7 || stats.Days[6] != time.Now().In(time.Local).Format(time.DateOnly) {
		t.Fatalf("days = %v, want the last 7 ending today", stats.Days)
	}
	triage := stats.Workflows["triage"]
	if len(triage.Days) != 7 || triage.Days[6] != (WorkflowDayCount{Runs: 2, Failed: 1}) || triage.Days[0] != (WorkflowDayCount{}) {
		t.Fatalf("triage days = %+v", triage.Days)
	}
	if triage.Last == nil || triage.Last.ID != "second" {
		t.Fatalf("last = %+v, want second", triage.Last)
	}
	// The run counts ride on the stats too, which the web UI refreshes on
	// every run change (LEG-717).
	if triage.Runs.Total != 2 || triage.Runs.Last30Days != 2 || triage.Runs.LastRunID != "second" {
		t.Fatalf("runs = %+v", triage.Runs)
	}
}

func TestWorkflowRunSummariesGiveCountsAndTheLastRunOfEachWorkflow(t *testing.T) {
	t.Parallel()
	s, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	now := time.Now()
	for _, run := range []store.WorkflowRun{
		{ID: "succeeded", WorkflowName: "triage", Status: "succeeded"},
		{ID: "failed", WorkflowName: "triage", Status: "failed"},
		{ID: "running", WorkflowName: "review-loop", Status: "running"},
	} {
		run.WorkflowTitle, run.DefinitionSource, run.DefinitionDigest = run.WorkflowName, "test", run.ID
		run.DefinitionJSON, run.InputsJSON, run.CurrentStepID = `{}`, `{}`, "a"
		if err := s.CreateWorkflowRun(ctx, run, nil); err != nil {
			t.Fatal(err)
		}
	}
	summaries, err := NewWorkflowService(s, nil).RunSummaries(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	triage := summaries["triage"]
	if triage.Total != 2 || triage.Last30Days != 2 || triage.Running != 0 || triage.LastRunID != "failed" || triage.LastStatus != "failed" || triage.LastRunAt == "" {
		t.Fatalf("triage = %+v", triage)
	}
	loop := summaries["review-loop"]
	if loop.Total != 1 || loop.Last30Days != 1 || loop.Running != 1 || loop.LastStatus != "running" {
		t.Fatalf("review-loop = %+v", loop)
	}
	if _, ok := summaries["never-run"]; ok {
		t.Fatal("a workflow with no runs has no summary")
	}
	later, err := NewWorkflowService(s, nil).RunSummaries(ctx, now.AddDate(0, 0, 31))
	if err != nil {
		t.Fatal(err)
	}
	if later["triage"].Total != 2 || later["triage"].Last30Days != 0 {
		t.Fatalf("31 days on, triage = %+v, want none in the last 30 days", later["triage"])
	}
}

func TestEveryBuiltInWorkflowHasAUsefulDescription(t *testing.T) {
	t.Parallel()
	learning, err := BuiltInLearningWorkflow(LearningWorkflowOptions{Adapter: "chimera", WorkingDir: "/tmp/project", PacketMaxItems: 25, PacketMaxBytes: 8192})
	if err != nil {
		t.Fatal(err)
	}
	consolidation, err := BuiltInConsolidationWorkflow("user", "", "", LearningWorkflowOptions{Adapter: "chimera", WorkingDir: "/tmp/project", PacketMaxItems: 25, PacketMaxBytes: 8192})
	if err != nil {
		t.Fatal(err)
	}
	for _, definition := range append(BuiltInWorkflows(), learning, consolidation) {
		if problem := workflowengine.DescriptionProblem(definition); problem != "" {
			t.Errorf("%s: %s", definition.Name, problem)
		}
		if strings.HasPrefix(definition.Description, "Built-in") {
			t.Errorf("%s: the description %q says what it is, not what it is for", definition.Name, definition.Description)
		}
	}
}
