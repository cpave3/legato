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

func TestPlanValidateAcceptsMarkdownWithoutTaskOrConfiguration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plan.md")
	if err := os.WriteFile(path, []byte("# Plan\n\nNo visuals are required.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LEGATO_TASK_ID", "")
	t.Setenv("LEGATO_CONFIG", filepath.Join(t.TempDir(), "missing-config.yaml"))

	var code int
	output := captureStdout(t, func() int {
		code = runCLI([]string{"plan", "validate", path})
		return code
	})
	if code != 0 {
		t.Fatalf("exit code = %d, output = %q", code, output)
	}
	if output != "Plan is valid.\n" {
		t.Fatalf("output = %q", output)
	}
}

func TestPlanValidateReportsAllVisualErrorsWithSourceLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plan.md")
	markdown := "# Plan\n\n```wireframe\nWireframe mobile\n  FancyPanel\n```\n\n```wireframe\nWireframe #start mobile\n  Button \"Next\" to=#missing\n```\n"
	if err := os.WriteFile(path, []byte(markdown), 0o644); err != nil {
		t.Fatal(err)
	}

	stderr, code := captureStderrWithCode(t, func() int {
		return runCLI([]string{"plan", "validate", path})
	})
	if code != exitUsage {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr)
	}
	for _, want := range []string{path + ":5: wireframe block 1", "FancyPanel", path + ":10: wireframe block 2", "#missing"} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("stderr %q does not contain %q", stderr, want)
		}
	}
}

func TestPlanCompleteCommandCleansApprovedBundle(t *testing.T) {
	dbPath, s := reviewCLITestStore(t)
	ctx := context.Background()
	if err := s.CreateTask(ctx, store.Task{ID: "task-1", Title: "Task", Status: "Doing"}); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(t.TempDir(), "cleanup-plan")
	if err := os.MkdirAll(bundle, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "plan.md"), []byte("# Plan\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "plan.json"), []byte(`{"schema_version":1,"title":"Plan"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := service.NewPlanService(s, nil, nil)
	view, err := svc.Submit(ctx, "task-1", "cleanup", bundle)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Approve(ctx, view.Plan.ID, true); err != nil {
		t.Fatal(err)
	}
	s.Close()
	configureReviewCLITest(t, dbPath)

	output := captureStdout(t, func() int {
		return runPlanCmd([]string{"complete", "--task", "task-1", "--name", "cleanup"})
	})
	var result service.PlanCompletionResult
	if err := json.Unmarshal([]byte(output), &result); err != nil {
		t.Fatal(err)
	}
	if result.Status != "completed" || !result.CleanedUp {
		t.Fatalf("result = %+v", result)
	}
	if _, err := os.Stat(bundle); !os.IsNotExist(err) {
		t.Fatalf("bundle still exists: %v", err)
	}
	s, err = storetest.Open(t, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	plan, err := s.GetPlan(ctx, view.Plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Status != "completed" || plan.CompletedAt == nil {
		t.Fatalf("plan = %+v", plan)
	}
}

// planDesignCLIStore is a store with task-1 and its design sidebar (frames
// desktop and phone), and the CLI configured to open it.
func planDesignCLIStore(t *testing.T) {
	t.Helper()
	dbPath, s := reviewCLITestStore(t)
	ctx := context.Background()
	if err := s.CreateTask(ctx, store.Task{ID: "task-1", Title: "Task", Status: "Doing"}); err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(t.TempDir(), "sidebar")
	files := map[string]string{
		"design.json": `{"schema_version":1,"title":"Sidebar","frames":[{"id":"desktop","name":"Desktop","entry":"d.html","width":1280,"height":800},{"id":"phone","name":"Phone","entry":"d.html","width":390,"height":844}]}`,
		"d.html":      "<h1>Sidebar</h1>",
	}
	if err := os.MkdirAll(bundle, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(bundle, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	designs := service.NewDesignService(s, service.NewDesignFileStore(filepath.Join(t.TempDir(), "files")), nil)
	if _, err := designs.Submit(ctx, service.DesignSubmitInput{TaskID: "task-1", BundleDir: bundle}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	configureReviewCLITest(t, dbPath)
}

func TestPlanValidateChecksDesignEmbedsAgainstTheTask(t *testing.T) {
	planDesignCLIStore(t)
	path := filepath.Join(t.TempDir(), "plan.md")
	write := func(markdown string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(markdown), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("# Plan\n\n```design\nname: sidebar\nframes: [phone]\n```\n")
	var code int
	output := captureStdout(t, func() int {
		code = runCLI([]string{"plan", "validate", path, "--task", "task-1"})
		return code
	})
	if code != 0 || output != "Plan is valid.\n" {
		t.Fatalf("exit %d, output %q", code, output)
	}

	write("# Plan\n\n```design\nname: sidebar\nframes: [watch]\n```\n\n```design\nname: nav\n```\n")
	stderr, code := captureStderrWithCode(t, func() int { return runCLI([]string{"plan", "validate", path, "--task", "task-1"}) })
	if code != exitUsage {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	for _, want := range []string{path + `:3: design block 1: design "sidebar" revision 1 has no frame "watch"`, path + `:8: design block 2: the task has no design named "nav"`} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("stderr %q does not contain %q", stderr, want)
		}
	}

	// LEGATO_TASK_ID is the task when no flag names one.
	write("# Plan\n\n```design\nname: sidebar\n```\n")
	t.Setenv("LEGATO_TASK_ID", "task-1")
	if code := runCLI([]string{"plan", "validate", path}); code != 0 {
		t.Fatalf("exit %d with LEGATO_TASK_ID", code)
	}
}

func TestPlanValidateNeedsATaskForADesignEmbed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plan.md")
	if err := os.WriteFile(path, []byte("# Plan\n\n```design\nname: sidebar\n```\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LEGATO_TASK_ID", "")
	stderr, code := captureStderrWithCode(t, func() int { return runCLI([]string{"plan", "validate", path}) })
	if code != exitUsage || !strings.Contains(stderr, path+":3: design block 1:") || !strings.Contains(stderr, "--task") {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}

func TestPlanValidateWarnsThatADesignBeatsAWireframe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plan.md")
	if err := os.WriteFile(path, []byte("# Plan\n\n```wireframe\nWireframe mobile\n  Button \"Save\" contained\n```\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LEGATO_TASK_ID", "")
	var code int
	stderr := captureStderr(t, func() { code = runCLI([]string{"plan", "validate", path}) })
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if !strings.Contains(stderr, "warning: "+path+":3: wireframe block 1:") || !strings.Contains(stderr, "legato design submit") {
		t.Fatalf("stderr %q", stderr)
	}
}
