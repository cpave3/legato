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

func writeCLIDesignBundle(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "sidebar")
	files := map[string]string{
		"design.json": `{"schema_version":1,"title":"Sidebar","frames":[{"id":"phone","name":"Phone","entry":"phone.html","width":390,"height":844}]}`,
		"phone.html":  "<!doctype html><h1>Phone</h1>",
	}
	for name, content := range files {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestDesignCommandsSubmitReadAndComplete(t *testing.T) {
	dbPath, s := reviewCLITestStore(t)
	ctx := context.Background()
	if err := s.CreateTask(ctx, store.Task{ID: "task-1", Title: "Task", Status: "Doing"}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	configureReviewCLITest(t, dbPath)
	bundle := writeCLIDesignBundle(t)

	out := captureStdout(t, func() int { return runDesignCmd([]string{"submit", bundle, "--task", "task-1", "--json"}) })
	var view service.DesignView
	if err := json.Unmarshal([]byte(out), &view); err != nil {
		t.Fatalf("submit output %q: %v", out, err)
	}
	if view.Design.Name != "sidebar" || view.Design.LatestRevision != 1 || view.Design.Status != service.DesignProposed || view.Design.AuthorTaskID != "" {
		t.Fatalf("design = %+v", view.Design)
	}

	s, err := storetest.Open(t, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	svc := service.NewDesignService(s, service.NewDesignFileStore(t.TempDir()), nil)
	x, y := 0.5, 0.25
	if _, err := svc.AddComment(ctx, view.Design.ID, service.DesignCommentInput{FrameID: "phone", X: &x, Y: &y, HintText: "Settings", Body: "Bigger"}); err != nil {
		t.Fatal(err)
	}
	s.Close()

	out = captureStdout(t, func() int { return runDesignCmd([]string{"feedback", "--task", "task-1", "--json"}) })
	var feedback service.DesignFeedback
	if err := json.Unmarshal([]byte(out), &feedback); err != nil {
		t.Fatalf("feedback output %q: %v", out, err)
	}
	if len(feedback.Comments) != 1 || feedback.Comments[0].FrameName != "Phone" || feedback.Comments[0].Element.Text != "Settings" {
		t.Fatalf("feedback = %+v", feedback)
	}

	out = captureStdout(t, func() int { return runDesignCmd([]string{"list", "--task", "task-1"}) })
	if !strings.Contains(out, "sidebar\tSidebar\trevision 1\tproposed\t1 open comments") {
		t.Fatalf("list = %q", out)
	}
	if code := runDesignCmd([]string{"complete", "--task", "task-1"}); code != exitInternal {
		t.Fatalf("completing a proposed design exited %d", code)
	}
	if code := runDesignCmd([]string{"show", "--task", "task-1", "--name", "other"}); code != exitNotFound {
		t.Fatalf("showing a missing design exited %d", code)
	}
	if code := runDesignCmd([]string{"submit", t.TempDir(), "--task", "task-1", "--name", "empty"}); code != exitUsage {
		t.Fatalf("submitting a folder with no design.json exited %d", code)
	}
	if code := runDesignCmd([]string{"withdraw", "--task", "task-1", "--name", "sidebar"}); code != 0 {
		t.Fatalf("withdraw exited %d", code)
	}
}

func TestDesignCommandsAreForwardedAndClassedForTheReeve(t *testing.T) {
	t.Parallel()
	if !forwardable([]string{"design", "submit", "x"}) || !forwardable([]string{"design", "feedback", "--json"}) {
		t.Fatal("design commands are not forwarded from the sandbox")
	}
	for args, want := range map[string]string{"design feedback --json": "read", "design list": "read", "design submit x": "change", "design withdraw": "change"} {
		if class, _ := classifyLegatoCommand(strings.Fields(args)); class != want {
			t.Fatalf("%s is %s, want %s", args, class, want)
		}
	}
}
