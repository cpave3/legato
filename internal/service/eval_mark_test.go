package service

import (
	"context"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

func evalTestTask(t *testing.T, db *store.Store, id string) {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339)
	if err := db.CreateTask(context.Background(), store.Task{ID: id, Title: "Task " + id, Status: "Backlog", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
}

// Either mark makes a task an eval task; nothing else does, not even
// Legato's other marks.
func TestIsEvalReadsEitherMark(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := storetest.New(t)
	for _, id := range []string{"evaltask", "shadowtk", "plaintsk", "learning"} {
		evalTestTask(t, db, id)
	}
	if err := MarkEval(ctx, db, "evaltask", EvalMark{Eval: "plan-proposal", Trial: "tr-1"}); err != nil {
		t.Fatal(err)
	}
	if err := MarkEvalShadow(ctx, db, "shadowtk", EvalMark{Eval: "prod-errors", Trial: "tr-2"}); err != nil {
		t.Fatal(err)
	}
	if err := db.SetTaskMetadata(ctx, "learning", []string{"legato", "learning_workflow"}, true); err != nil {
		t.Fatal(err)
	}
	marks, err := ReadEvalMarks(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{"evaltask": true, "shadowtk": true, "plaintsk": false, "learning": false, "": false, "gone": false} {
		got, err := IsEval(ctx, db, id)
		if err != nil {
			t.Fatal(err)
		}
		if got != want || marks.IsEval(id) != want {
			t.Errorf("%q: IsEval = %v, marks.IsEval = %v, want %v", id, got, marks.IsEval(id), want)
		}
	}
	task, err := db.GetTask(ctx, "evaltask")
	if err != nil {
		t.Fatal(err)
	}
	metadata, err := store.ParseTaskMetadata(task.Metadata)
	if err != nil {
		t.Fatal(err)
	}
	if mark, ok := EvalMarkOf(metadata); !ok || mark != (EvalMark{Eval: "plan-proposal", Trial: "tr-1"}) {
		t.Errorf("EvalMarkOf = %+v, %v", mark, ok)
	}
}

// A run started under an eval mark is marked, and so is every child run it
// calls, through the run's own task.
func TestAChildRunOfAMarkedRunIsMarked(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newCallFixture(t, shipMilestone)
	marked, err := f.svc.Start(WithEvalRun(ctx, EvalShadowMarkKey, EvalMark{Eval: "ship", Trial: "tr-9"}), f.definition(t, "ship-milestone"), map[string]string{"milestone": "M-1", "repo": customRepo})
	if err != nil {
		t.Fatal(err)
	}
	twin, err := f.svc.Start(ctx, f.definition(t, "ship-milestone"), map[string]string{"milestone": "M-2", "repo": customRepo})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		run  *store.WorkflowRunView
		want bool
	}{{marked, true}, {twin, false}} {
		children := f.children(t, c.run.Run.ID)
		if len(children) != 1 {
			t.Fatalf("%s has %d children", c.run.Run.ID, len(children))
		}
		child := children[0]
		for _, runID := range []string{c.run.Run.ID, child.ID} {
			if got, err := IsEvalRun(ctx, f.store, runID); err != nil || got != c.want {
				t.Errorf("IsEvalRun(%s) = %v, %v; want %v", runID, got, err, c.want)
			}
		}
		if got, err := IsEval(ctx, f.store, child.TaskID); err != nil || got != c.want {
			t.Errorf("IsEval(child task %s) = %v, %v; want %v", child.TaskID, got, err, c.want)
		}
		marks, err := ReadEvalMarks(ctx, f.store)
		if err != nil {
			t.Fatal(err)
		}
		if marks.IsEvalRun(child.ID) != c.want || marks.IsEval(child.TaskID) != c.want {
			t.Errorf("marks: run %v task %v, want %v", marks.IsEvalRun(child.ID), marks.IsEval(child.TaskID), c.want)
		}
	}
	// The child's own task carries the mark, as the parent's does.
	task, err := f.store.GetTask(ctx, f.children(t, marked.Run.ID)[0].TaskID)
	if err != nil {
		t.Fatal(err)
	}
	metadata, _ := store.ParseTaskMetadata(task.Metadata)
	if _, ok := metadata["legato"].(map[string]any)[EvalShadowMarkKey]; !ok {
		t.Errorf("child task metadata = %v, want the shadow mark", metadata)
	}
}

// A run's own task is made with its eval mark, never marked after it is
// committed: a mark that cannot be written leaves no task behind, unmarked
// (review of LEG-916).
func TestARunWhoseEvalMarkCannotBeWrittenLeavesNoTask(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newCallFixture(t, shipMilestone)
	before, err := f.store.ListAllTasks(ctx)
	if err != nil {
		t.Fatal(err)
	}

	_, err = f.svc.Start(WithEvalRun(ctx, EvalMarkKey, EvalMark{}), f.definition(t, "ship-milestone"), map[string]string{"milestone": "M-1", "repo": customRepo})

	if err == nil {
		t.Fatal("a run with a mark naming no eval started")
	}
	after, err := f.store.ListAllTasks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Fatalf("tasks %d before, %d after a refused run: %+v", len(before), len(after), after)
	}
}
