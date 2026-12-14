package service

import (
	"context"
	"errors"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// Cancelling an eval's trials: its pending trials are skipped as
// cancelled and never start; a running trial's run is cancelled, and the
// trial ends unscored as cancelled, its world torn down as for any ended
// trial.

func TestCancellingAnEvalSkipsItsPendingTrialsAndTheStarterNeverStartsThem(t *testing.T) {
	t.Parallel()
	f := newPureFixture(t)
	ctx := context.Background()
	f.writeEval(t, "a", "nightly", "")
	if _, err := f.pure.Run(ctx, "a", EvalPureRunRequest{}); err != nil {
		t.Fatal(err)
	}
	cancelled, err := f.pure.Cancel(ctx, "a", EvalCancelRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(cancelled.Skipped) != 8 || len(cancelled.Cancelled) != 0 {
		t.Fatalf("skipped %d, cancelled %d; want 8 and 0", len(cancelled.Skipped), len(cancelled.Cancelled))
	}
	for _, cell := range f.cells(t, "a") {
		if cell.Status != store.EvalTrialSkipped || cell.Reason != EvalTrialCancelled {
			t.Fatalf("cell %s is %s (%q)", cellKey(cell), cell.Status, cell.Reason)
		}
	}
	f.pure.StartPending(ctx)
	if n := len(f.running(t)); n != 0 || len(f.spawner.byStep) != 0 {
		t.Fatalf("%d trials started after the cancel, %d agents", n, len(f.spawner.byStep))
	}
}

func TestCancellingNamedTrialsSkipsOnlyThem(t *testing.T) {
	t.Parallel()
	f := newPureFixture(t)
	ctx := context.Background()
	f.writeEval(t, "a", "nightly", "")
	f.writeEval(t, "b", "nightly", "")
	for _, name := range []string{"a", "b"} {
		if _, err := f.pure.Run(ctx, name, EvalPureRunRequest{}); err != nil {
			t.Fatal(err)
		}
	}
	cells := f.cells(t, "a")
	first, second := cells[0], cells[1]
	if _, err := f.pure.Cancel(ctx, "a", EvalCancelRequest{Trials: []string{first.ID, f.cells(t, "b")[0].ID}}); !errors.Is(err, ErrEvalCancelRequest) {
		t.Fatalf("a trial of another eval named: %v, want ErrEvalCancelRequest", err)
	}
	if _, err := f.pure.Cancel(ctx, "nowhere", EvalCancelRequest{}); !errors.Is(err, ErrEvalNotFound) {
		t.Fatalf("an eval that does not exist: %v, want ErrEvalNotFound", err)
	}
	cancelled, err := f.pure.Cancel(ctx, "a", EvalCancelRequest{Trials: []string{first.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if len(cancelled.Skipped) != 1 || cancelled.Skipped[0].ID != first.ID {
		t.Fatalf("skipped %+v", cancelled.Skipped)
	}
	f.pure.StartPending(ctx)
	running := f.running(t)
	startedA := false
	for _, trial := range running {
		if trial.ID == first.ID {
			t.Fatal("the cancelled trial started")
		}
		startedA = startedA || trial.ID == second.ID
	}
	if !startedA {
		t.Fatalf("a's next trial did not start: running %+v", running)
	}
	for _, cell := range f.cells(t, "b") {
		if cell.Status == store.EvalTrialSkipped {
			t.Fatalf("b's cell %s was skipped", cellKey(cell))
		}
	}
	// Cancelling it again leaves it as it is.
	again, err := f.pure.Cancel(ctx, "a", EvalCancelRequest{Trials: []string{first.ID}})
	if err != nil || len(again.Skipped) != 0 || len(again.Cancelled) != 0 || len(again.Left) != 1 {
		t.Fatalf("cancelling it again: %+v (%v)", again, err)
	}
}

func TestCancellingARunningTrialCancelsItsRunAndEndsItUnscored(t *testing.T) {
	t.Parallel()
	f := newPureFixture(t)
	ctx := context.Background()
	f.writeEval(t, "a", "nightly", "")
	if _, err := f.pure.Run(ctx, "a", EvalPureRunRequest{}); err != nil {
		t.Fatal(err)
	}
	f.pure.StartPending(ctx)
	running := f.running(t)
	if len(running) != 1 {
		t.Fatalf("%d running", len(running))
	}
	trial := running[0]
	if listed := f.cells(t, "a")[0]; listed.ID != trial.ID || listed.RunStatus != "running" {
		t.Fatalf("the trial is listed with run status %q", listed.RunStatus)
	}
	cancelled, err := f.pure.Cancel(ctx, "a", EvalCancelRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(cancelled.Cancelled) != 1 || cancelled.Cancelled[0].ID != trial.ID || len(cancelled.Skipped) != 7 {
		t.Fatalf("cancelled %+v, skipped %d", cancelled.Cancelled, len(cancelled.Skipped))
	}
	got, err := f.db.GetEvalTrial(ctx, trial.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != store.EvalTrialUnscored || got.Reason != EvalTrialCancelled {
		t.Fatalf("the trial is %s (%q), want unscored (cancelled)", got.Status, got.Reason)
	}
	view, err := f.db.GetWorkflowRun(ctx, *trial.RunID)
	if err != nil || view.Run.Status != "cancelled" {
		t.Fatalf("its run is %q (%v)", view.Run.Status, err)
	}
	if listed := f.cells(t, "a")[0]; listed.RunStatus != "cancelled" {
		t.Fatalf("the trial is listed with run status %q", listed.RunStatus)
	}
	if !f.worlds.tornDown(trial.ID) || got.WorldDir != "" {
		t.Fatalf("its world was not torn down (world %q)", got.WorldDir)
	}
	f.pure.StartPending(ctx)
	if n := len(f.running(t)); n != 0 {
		t.Fatalf("%d trials started after the cancel", n)
	}
}
