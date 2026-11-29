package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

func TestTaskNoteExecutorPersistsJiraBackedNoteLocally(t *testing.T) {
	t.Parallel()
	db, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	provider, remoteID := "jira", "LEG-42"
	if err := db.CreateTask(context.Background(), store.Task{ID: "LEG-42", Title: "Timeout", Provider: &provider, RemoteID: &remoteID}); err != nil {
		t.Fatal(err)
	}
	artifact := filepath.Join(t.TempDir(), "triage.md")
	if err := os.WriteFile(artifact, []byte("## Triage\n\nBlocked by missing logs."), 0600); err != nil {
		t.Fatal(err)
	}
	executor := NewTaskNoteExecutor(db)
	result, err := executor.Start(context.Background(), ResolvedWorkflowStep{RunID: "wr-1", StepID: "note", AttemptID: "wa-1", With: map[string]any{
		"task": map[string]any{"id": "LEG-42"}, "body_path": artifact,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "succeeded" {
		t.Fatalf("status = %q", result.Status)
	}
	notes, err := db.ListTaskNotes(context.Background(), "LEG-42")
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 1 || notes[0].Body != "## Triage\n\nBlocked by missing logs." || notes[0].Source != "workflow" {
		t.Fatalf("notes = %#v", notes)
	}
	if result.Outputs["note_id"] != notes[0].ID || result.Outputs["task_id"] != "LEG-42" {
		t.Fatalf("outputs = %#v", result.Outputs)
	}
}
