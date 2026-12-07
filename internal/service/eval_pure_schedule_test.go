package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// Pure eval schedules, pending expiry and infra endings (LEG-930, spec
// LEG-905 § Pure evals): driven through EvalPure and EvalBudgets on a fake
// clock, with the fake spawner and worlds of eval_pure_test.go.

// writeScheduled writes a pure eval of pureEval with a schedule (its YAML
// flow mapping).
func (f *pureFixture) writeScheduled(t *testing.T, name, schedule string) {
	t.Helper()
	writeAt(t, f.evals, name+".eval.yaml", fmt.Sprintf(pureEval, name, "nightly", "")+"schedule: "+schedule+"\n")
}

// dueTimes are the distinct due times of an eval's cells, oldest first.
func (f *pureFixture) dueTimes(t *testing.T, eval string) []string {
	t.Helper()
	var out []string
	for _, c := range f.cells(t, eval) {
		if len(out) == 0 || out[len(out)-1] != c.DueAt {
			out = append(out, c.DueAt)
		}
	}
	return out
}

func at(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

// A scheduled pure eval makes every cell of a due time once, however often
// it ticks; due times missed while no tick came are skipped (catch_up:
// skip, the default).
func TestAScheduledPureEvalRunsEachDueTimeOnceAndSkipsMissedOnes(t *testing.T) {
	t.Parallel()
	f := newPureFixture(t)
	ctx := context.Background()
	f.writeScheduled(t, "nightly", `{ every: daily, at: "02:00", timezone: UTC }`)
	f.writeEval(t, "unscheduled", "nightly", "")

	f.now = at(t, "2026-12-07T02:01:00Z")
	runs, err := f.pure.TickSchedules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].Eval != "nightly" || len(runs[0].Cells) != 8 || runs[0].DueAt != "2026-12-07T02:00:00Z" {
		t.Fatalf("the first tick made %+v", runs)
	}
	f.now = at(t, "2026-12-07T02:03:00Z")
	if runs, err := f.pure.TickSchedules(ctx); err != nil || len(runs) != 0 {
		t.Fatalf("a second tick of the same due time made %+v (%v)", runs, err)
	}
	if n := len(f.cells(t, "nightly")); n != 8 {
		t.Fatalf("%d cells after two ticks", n)
	}
	// No tick came for two days: 8 and 9 December are skipped.
	f.now = at(t, "2026-12-09T02:30:00Z")
	if runs, err := f.pure.TickSchedules(ctx); err != nil || len(runs) != 0 {
		t.Fatalf("a late tick made %+v (%v); missed due times are skipped", runs, err)
	}
	f.now = at(t, "2026-12-10T02:00:30Z")
	if _, err := f.pure.TickSchedules(ctx); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(f.dueTimes(t, "nightly"), " ")
	if got != "2026-12-07T02:00:00Z 2026-12-10T02:00:00Z" {
		t.Fatalf("due times run: %s", got)
	}
	if len(f.cells(t, "unscheduled")) != 0 {
		t.Fatal("an eval with no schedule ran")
	}
}

// catch_up: once runs the newest missed due time once, after a due time
// has run; enabled: false runs none.
func TestAScheduleCatchesUpOnceOrIsOff(t *testing.T) {
	t.Parallel()
	f := newPureFixture(t)
	ctx := context.Background()
	f.writeScheduled(t, "once", `{ every: daily, at: "02:00", timezone: UTC, catch_up: once }`)
	f.writeScheduled(t, "off", `{ every: daily, at: "02:00", timezone: UTC, enabled: false }`)

	// Never run: nothing to catch up.
	f.now = at(t, "2026-12-06T09:00:00Z")
	if runs, err := f.pure.TickSchedules(ctx); err != nil || len(runs) != 0 {
		t.Fatalf("a schedule that never ran caught up %+v (%v)", runs, err)
	}
	f.now = at(t, "2026-12-07T02:01:00Z")
	if _, err := f.pure.TickSchedules(ctx); err != nil {
		t.Fatal(err)
	}
	f.now = at(t, "2026-12-09T09:00:00Z")
	for range 2 {
		if _, err := f.pure.TickSchedules(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(f.dueTimes(t, "once"), " "); got != "2026-12-07T02:00:00Z 2026-12-09T02:00:00Z" {
		t.Fatalf("due times run: %s; want 7 December, then one catch-up for 9 December", got)
	}
	if len(f.cells(t, "off")) != 0 {
		t.Fatal("a schedule with enabled: false ran")
	}
}

// Cells over budget wait pending, go on when their budget allows (the
// next local day), and after 7 days pending are skipped (budget_expired).
// A cell only queued behind others never expires.
func TestOverBudgetCellsWaitPendingThenExpireAfterSevenDays(t *testing.T) {
	t.Parallel()
	f := newPureFixture(t)
	ctx := context.Background()
	f.writeEval(t, "tidy", "nightly", "")
	f.writeEval(t, "other", "nightly", "")
	start := at(t, "2026-12-07T02:00:00Z")
	f.now = start
	if _, err := f.pure.Run(ctx, "tidy", EvalPureRunRequest{}); err != nil {
		t.Fatal(err)
	}
	budgets := NewEvalBudgets(f.db, EvalBudgetOptions{Work: []EvalBudgetWork{EvalTrialWaits(f.db)}, Now: f.clock})

	// Day one: the budget is spent; the cells wait.
	f.budget = EvalBudgetSpent + ": trials_per_day 2 of 2 trials today"
	f.pure.StartPending(ctx)
	if c := f.cells(t, "tidy")[0]; c.Status != store.EvalTrialPending || !IsEvalBudgetWait(c.Reason) {
		t.Fatalf("the first cell is %s (%q); want pending on its budget", c.Status, c.Reason)
	}
	// Made the same day, never asked: queued.
	if _, err := f.pure.Run(ctx, "other", EvalPureRunRequest{}); err != nil {
		t.Fatal(err)
	}
	// Six days on they still wait.
	f.now = start.Add(6 * 24 * time.Hour)
	if err := budgets.ExpireWaits(ctx); err != nil {
		t.Fatal(err)
	}
	if c := f.cells(t, "tidy")[0]; c.Status != store.EvalTrialPending {
		t.Fatalf("after 6 days the cell is %s (%q)", c.Status, c.Reason)
	}
	// Past 7 days they expire; the queued cells do not.
	f.now = start.Add(EvalBudgetExpiry + time.Minute)
	if err := budgets.ExpireWaits(ctx); err != nil {
		t.Fatal(err)
	}
	for _, c := range f.cells(t, "tidy") {
		if c.Status != store.EvalTrialSkipped || c.Reason != EvalBudgetExpired {
			t.Fatalf("after 7 days a cell is %s (%q); want skipped (%s)", c.Status, c.Reason, EvalBudgetExpired)
		}
	}
	other := f.cells(t, "other")[0]
	if other.Status != store.EvalTrialPending || other.Reason != EvalPendingQueued {
		t.Fatalf("a queued cell is %s (%q)", other.Status, other.Reason)
	}
	// The budget allows again: the queued cell starts.
	f.budget = ""
	f.pure.StartPending(ctx)
	if c := f.cells(t, "other")[0]; c.Status != store.EvalTrialApplied {
		t.Fatalf("the queued cell is %s (%q) once the budget allows", c.Status, c.Reason)
	}
}

// A cell queued for days before its budget held it waits its 7 days from
// the hold, not from when it was made.
func TestACellsBudgetWaitCountsFromWhenTheBudgetHeldIt(t *testing.T) {
	t.Parallel()
	f := newPureFixture(t)
	ctx := context.Background()
	f.writeEval(t, "tidy", "nightly", "")
	start := at(t, "2026-12-07T02:00:00Z")
	f.now = start
	if _, err := f.pure.Run(ctx, "tidy", EvalPureRunRequest{}); err != nil {
		t.Fatal(err)
	}
	budgets := NewEvalBudgets(f.db, EvalBudgetOptions{Work: []EvalBudgetWork{EvalTrialWaits(f.db)}, Now: f.clock})
	held := start.Add(3 * 24 * time.Hour)
	f.now = held
	f.budget = EvalBudgetSpent + ": trials_per_day 2 of 2 trials today"
	f.pure.StartPending(ctx)
	// Asked again the next day: still the first hold.
	f.now = held.Add(24 * time.Hour)
	f.pure.StartPending(ctx)

	f.now = start.Add(EvalBudgetExpiry + time.Minute)
	if err := budgets.ExpireWaits(ctx); err != nil {
		t.Fatal(err)
	}
	if c := f.cells(t, "tidy")[0]; c.Status != store.EvalTrialPending || !IsEvalBudgetWait(c.Reason) {
		t.Fatalf("7 days after it was made, 4 after its hold, the cell is %s (%q)", c.Status, c.Reason)
	}
	f.now = held.Add(EvalBudgetExpiry + time.Minute)
	if err := budgets.ExpireWaits(ctx); err != nil {
		t.Fatal(err)
	}
	if c := f.cells(t, "tidy")[0]; c.Status != store.EvalTrialSkipped || c.Reason != EvalBudgetExpired {
		t.Fatalf("7 days after its hold the cell is %s (%q)", c.Status, c.Reason)
	}
}

// A trial whose run fails for an infrastructure reason (its agent
// interrupted, its spawn refused, no broker) ends unscored: infra (<code>),
// is torn down, and frees its place for the next cell. The step's own
// on_failure never keeps such a trial's run going.
func TestAnInfraFailureEndsAPureTrialUnscoredAndFreesItsSlot(t *testing.T) {
	t.Parallel()
	for code, refusal := range map[string]error{
		WorkflowStepSpawnRefused: errors.New("tmux refused the session"),
		WorkflowStepNoBroker:     fmt.Errorf("start: %w", ErrSandboxNoBroker),
	} {
		t.Run(code, func(t *testing.T) {
			t.Parallel()
			f := newPureFixture(t)
			ctx := context.Background()
			eval := strings.Replace(fmt.Sprintf(pureEval, "tidy", "nightly", ""), "      title: Work\n", "      title: Work\n      on_failure: continue\n", 1)
			writeAt(t, f.evals, "tidy.eval.yaml", eval)
			f.spawner.refuse = refusal
			if _, err := f.pure.Run(ctx, "tidy", EvalPureRunRequest{}); err != nil {
				t.Fatal(err)
			}
			f.max = 1
			f.pure.StartPending(ctx)
			first := f.cells(t, "tidy")[0]
			if first.RunID == nil {
				t.Fatalf("the first cell did not start: %s (%q)", first.Status, first.Reason)
			}
			view, err := f.db.GetWorkflowRun(ctx, *first.RunID)
			if err != nil {
				t.Fatal(err)
			}
			if view.Run.Status != "failed" {
				t.Fatalf("the trial's run is %s; an infra failure fails it whatever on_failure says", view.Run.Status)
			}
			f.pure.Sweep(ctx)
			first = f.cells(t, "tidy")[0]
			if first.Status != store.EvalTrialUnscored || first.Reason != EvalInfra+": "+code {
				t.Fatalf("the trial is %s (%q)", first.Status, first.Reason)
			}
			if !f.worlds.tornDown(first.ID) {
				t.Fatal("the trial's world was left")
			}
			f.spawner.refuse = nil
			f.pure.StartPending(ctx)
			if next := f.cells(t, "tidy")[1]; next.Status != store.EvalTrialApplied {
				t.Fatalf("the next cell is %s (%q); the ended trial's place was not freed", next.Status, next.Reason)
			}
		})
	}
}

// A pure trial whose agent was lost in a crash (the agent service fails
// its step interrupted) ends unscored: infra (interrupted) and frees its
// place.
func TestAnInterruptedPureTrialEndsUnscoredInfra(t *testing.T) {
	t.Parallel()
	f := newPureFixture(t)
	ctx := context.Background()
	f.writeEval(t, "tidy", "nightly", "")
	if _, err := f.pure.Run(ctx, "tidy", EvalPureRunRequest{}); err != nil {
		t.Fatal(err)
	}
	f.max = 1
	f.pure.StartPending(ctx)
	first := f.cells(t, "tidy")[0]
	view, err := f.db.GetWorkflowRun(ctx, *first.RunID)
	if err != nil {
		t.Fatal(err)
	}
	attempt := view.Attempts[0]
	if _, err := f.db.FailWorkflowStepWith(ctx, attempt.RunID, attempt.Path, attempt.ID,
		store.StepFailure{Message: "lost", Code: WorkflowStepInterrupted, Final: true}); err != nil {
		t.Fatal(err)
	}
	f.pure.Sweep(ctx)
	first = f.cells(t, "tidy")[0]
	if first.Status != store.EvalTrialUnscored || first.Reason != EvalInfra+": "+WorkflowStepInterrupted {
		t.Fatalf("the trial is %s (%q)", first.Status, first.Reason)
	}
	f.pure.StartPending(ctx)
	if next := f.cells(t, "tidy")[1]; next.Status != store.EvalTrialApplied {
		t.Fatalf("the next cell is %s (%q)", next.Status, next.Reason)
	}
}
