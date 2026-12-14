package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

// Budgets the operator controls: evals.budgets off lifts every eval's own
// caps and the global caps, never the meters; evals.trials_per_day caps
// every eval's trials together; `legato eval run --over-budget` makes cells
// the eval's own caps do not hold; `legato eval release` frees cells a
// budget holds.

func TestBudgetsOffLiftsEveryCapButTheMeters(t *testing.T) {
	t.Parallel()
	e := budgetEval(t, "{ scorer_tokens_per_day: 1000, meter_ceiling: 50 }")
	judge := EvalDraw{Agent: "claude-code"}
	settings := config.EvalsConfig{Budgets: config.EvalBudgetsOff}
	budgets, _, quota := newDirectBudgets(t, EvalBudgetOptions{
		ScorerTokens: func(context.Context, string, time.Time, time.Time) (int64, error) { return 1000, nil },
		Settings:     func(context.Context) config.EvalsConfig { return settings },
	})
	ctx := context.Background()
	ask := func() string {
		t.Helper()
		reason, err := budgets.Check(ctx, EvalBudgetAsk{Eval: e, Spend: EvalSpendJudgement, Draws: []EvalDraw{judge}})
		if err != nil {
			t.Fatal(err)
		}
		return reason
	}
	if reason := ask(); reason != "" {
		t.Fatalf("budgets off over the judge's tokens: reason %q, want none", reason)
	}
	quota.set(judge, EvalMeter{Meter: "claude.five_hour", Percent: 60, Read: true})
	if reason := ask(); !strings.HasPrefix(reason, EvalSkipMeterCeiling) {
		t.Fatalf("budgets off at the ceiling: reason %q, want meter_ceiling", reason)
	}
	quota.set(judge)
	settings.Budgets = config.EvalBudgetsEnforce
	if reason := ask(); !strings.HasPrefix(reason, EvalBudgetSpent+": scorer_tokens_per_day") {
		t.Fatalf("budgets enforced: reason %q, want the eval's cap", reason)
	}
}

// pureBudgetFixture is a pure fixture whose cells are checked by real
// budgets over its database, with settings the test sets.
func pureBudgetFixture(t *testing.T, settings *config.EvalsConfig) *pureFixture {
	t.Helper()
	f := newPureFixture(t)
	var mu sync.Mutex
	budgets := NewEvalBudgets(f.db, EvalBudgetOptions{Settings: func(context.Context) config.EvalsConfig {
		mu.Lock()
		defer mu.Unlock()
		return *settings
	}})
	f.pure.opts.Budget = budgets.Check
	return f
}

func TestTheGlobalTrialsCapHoldsEveryEvalsCellsTogether(t *testing.T) {
	t.Parallel()
	settings := config.EvalsConfig{TrialsPerDay: 1}
	f := pureBudgetFixture(t, &settings)
	ctx := context.Background()
	f.writeEval(t, "a", "nightly", "")
	f.writeEval(t, "b", "nightly", "")
	for _, name := range []string{"a", "b"} {
		if _, err := f.pure.Run(ctx, name, EvalPureRunRequest{OverBudget: true}); err != nil {
			t.Fatal(err)
		}
	}
	f.pure.StartPending(ctx)
	if n := len(f.running(t)); n != 1 {
		t.Fatalf("%d trials started, want 1: evals.trials_per_day is 1", n)
	}
	held := f.cells(t, "b")[0]
	if held.Status != store.EvalTrialPending || !strings.HasPrefix(held.Reason, EvalBudgetSpent+": evals.trials_per_day 1 of 1") {
		t.Fatalf("b's first cell is %s (%q); want pending on evals.trials_per_day, which --over-budget does not lift", held.Status, held.Reason)
	}
	settings.Budgets = config.EvalBudgetsOff
	f.pure.StartPending(ctx)
	if n := len(f.running(t)); n != 2 {
		t.Fatalf("%d trials running with budgets off, want 2", n)
	}
}

func TestARunOverBudgetMakesCellsTheEvalsOwnCapsDoNotHold(t *testing.T) {
	t.Parallel()
	f := newPureFixture(t)
	ctx := context.Background()
	var asked []bool
	f.pure.opts.Budget = func(_ context.Context, ask EvalBudgetAsk) (string, error) {
		asked = append(asked, ask.OverBudget)
		if ask.OverBudget {
			return "", nil
		}
		return EvalBudgetSpent + ": trials_per_day 3 of 3 trials today", nil
	}
	f.writeEval(t, "a", "nightly", "")
	run, err := f.pure.Run(ctx, "a", EvalPureRunRequest{OverBudget: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, cell := range run.Cells {
		if !cell.OverBudget {
			t.Fatalf("cell %s is not marked over budget", cellKey(cell))
		}
	}
	f.pure.StartPending(ctx)
	if len(asked) != 1 || !asked[0] {
		t.Fatalf("the budget was asked %v, want once over budget", asked)
	}
	if n := len(f.running(t)); n != 1 {
		t.Fatalf("%d trials started, want 1", n)
	}
}

func TestReleasingHeldCellsStartsThemWithTheEvalsCapsLifted(t *testing.T) {
	t.Parallel()
	f := newPureFixture(t)
	ctx := context.Background()
	f.pure.opts.Budget = func(_ context.Context, ask EvalBudgetAsk) (string, error) {
		if ask.OverBudget {
			return "", nil
		}
		return EvalBudgetSpent + ": trials_per_day 3 of 3 trials today", nil
	}
	f.writeEval(t, "a", "nightly", "")
	if _, err := f.pure.Run(ctx, "a", EvalPureRunRequest{}); err != nil {
		t.Fatal(err)
	}
	f.pure.StartPending(ctx)
	first := f.cells(t, "a")[0]
	if first.Status != store.EvalTrialPending || !IsEvalBudgetWait(first.Reason) {
		t.Fatalf("the first cell is %s (%q), want held by its budget", first.Status, first.Reason)
	}
	if _, err := f.pure.Release(ctx, "a", EvalReleaseRequest{Trials: []string{"et-none"}}); !errors.Is(err, ErrEvalReleaseRequest) {
		t.Fatalf("releasing another eval's trial: %v, want ErrEvalReleaseRequest", err)
	}
	if _, err := f.pure.Release(ctx, "nope", EvalReleaseRequest{}); !errors.Is(err, ErrEvalNotFound) {
		t.Fatalf("releasing no eval: %v, want ErrEvalNotFound", err)
	}
	one, err := f.pure.Release(ctx, "a", EvalReleaseRequest{Trials: []string{first.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if len(one.Released) != 1 || one.Released[0].ID != first.ID || one.Released[0].Reason != EvalPendingQueued {
		t.Fatalf("released %+v, want only %s, queued again", one.Released, first.ID)
	}
	if second, _ := f.db.GetEvalTrial(ctx, f.cells(t, "a")[1].ID); second.OverBudget {
		t.Fatal("a cell not named was released")
	}
	metered := f.cells(t, "a")[2]
	if err := f.db.HoldEvalTrial(ctx, metered.ID, EvalSkipMeterCeiling+": claude.five_hour at 90% (ceiling 80%)", time.Now()); err != nil {
		t.Fatal(err)
	}
	rest, err := f.pure.Release(ctx, "a", EvalReleaseRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if len(rest.Released) != 6 || slices.ContainsFunc(rest.Released, func(c store.EvalTrial) bool { return c.ID == metered.ID }) {
		t.Fatalf("released %d held cells, want the other 6: release never lifts a meter's hold", len(rest.Released))
	}
	f.pure.StartPending(ctx)
	started, err := f.db.GetEvalTrial(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if started.RunID == nil || !started.OverBudget {
		t.Fatalf("the released cell is %s (%q) run %v, over budget %v; want started over budget", started.Status, started.Reason, started.RunID, started.OverBudget)
	}
	named, err := f.pure.Release(ctx, "a", EvalReleaseRequest{Trials: []string{first.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if len(named.Released) != 0 || len(named.Left) != 1 {
		t.Fatalf("releasing a started cell: released %d, left %d; want 0 and 1", len(named.Released), len(named.Left))
	}
}
