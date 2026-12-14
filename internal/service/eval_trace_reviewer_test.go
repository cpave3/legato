package service

import (
	"context"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// The reviewer's cost in the trace (LEG-1089): a review pass's reviewer is
// started by the review engine, not by its step, so it is counted to the
// step's attempt through its usage span (role reviewer).

// reviewerTrace is a pass step's run whose reviewer, ex-rev, began its
// span 20 seconds before the step's attempt: its requests before its span
// are not the pass's; those after are.
func reviewerTrace(t *testing.T) (traceFixture, string) {
	t.Helper()
	ctx := context.Background()
	f := newTraceFixture(t, "waiting")
	started, ok := parseStoreTime(f.attempt(0).StartedAt)
	if !ok {
		t.Fatalf("attempt started %q", f.attempt(0).StartedAt)
	}
	exec := f.execution(t, store.Execution{ID: "ex-rev", Role: "reviewer"}, started.Add(-time.Hour), nil, ptr("1.0"))
	span := started.Add(-20 * time.Second)
	if err := f.db.AddUsageSpan(ctx, store.UsageSpan{ExecutionID: exec, StartedAt: started.Add(-time.Hour), Role: "author"}); err != nil {
		t.Fatal(err)
	}
	if err := f.db.AddUsageSpan(ctx, store.UsageSpan{ExecutionID: exec, StartedAt: span, Role: store.UsageRoleReviewer, LoopID: "rl-1", Pass: 1,
		AttemptID: f.attempt(0).ID}); err != nil {
		t.Fatal(err)
	}
	if err := f.db.RecordUsageEvents(ctx, []store.UsageEvent{
		traceUsage(exec, "before", "model-a", span.Add(-time.Minute), 5000, 5000, ptr(int64(1))),
		traceUsage(exec, "brief", "model-a", span.Add(time.Second), 300, 20, ptr(int64(1))),
		traceUsage(exec, "review", "model-a", started.Add(500*time.Millisecond), 600, 80, ptr(int64(1))),
	}); err != nil {
		t.Fatal(err)
	}
	f.complete(t, 0)
	return f, exec
}

func TestAPassStepsReviewerIsCountedToItsAttemptFromItsSpan(t *testing.T) {
	t.Parallel()
	f, exec := reviewerTrace(t)
	got := f.trace(t).Steps[0].Attempts[0]
	if got.ExecutionID != exec {
		t.Fatalf("execution = %q; want the reviewer's", got.ExecutionID)
	}
	if got.Tokens.Value == nil || got.Tokens.Value.Total != 1000 || got.Tokens.Coverage.State != CoverageCaptured {
		t.Fatalf("tokens = %+v; want the reviewer's requests since its span began", got.Tokens)
	}
	// Its wall time runs from when its span began.
	if got.WallMS.Value == nil || *got.WallMS.Value < 20000 {
		t.Fatalf("wall = %v; want from the reviewer's span", valueOf(got.WallMS.Value))
	}
	if got.ToolVersion.Value == nil || *got.ToolVersion.Value != "1.0" {
		t.Fatalf("tool version = %+v", got.ToolVersion)
	}
}

// A threshold scorer on the reviewer's tokens at the pass step passes or
// fails as its threshold says.
func TestAThresholdOnTheReviewersTokensPassesOrFails(t *testing.T) {
	t.Parallel()
	f, _ := reviewerTrace(t)
	trace := f.trace(t)
	facts := &scoreFacts{run: f.run.Run, view: f.run, trace: trace}
	target := scoreTarget{path: "work", attempt: &f.run.Attempts[0]}
	for limit, pass := range map[string]bool{"2000": true, "500": false} {
		e, diagnostics := workflowengine.CheckEval("e.eval.yaml", []byte("name: e\nkind: live\nsubject: { workflow: w }\nscorers:\n"+
			"  - { name: reviewer, kind: threshold, at: { step: work }, type: pass, metric: trace.tokens.total, threshold: { lt: "+limit+" } }\n"))
		if e == nil || len(diagnostics) > 0 {
			t.Fatalf("eval: %v", diagnostics)
		}
		got := scoreThreshold(context.Background(), EvalScoreRequest{Scorer: e.Scorers[0], Input: facts.input(f.run, target), TokensCaptured: true})
		if got.Status != workflowengine.ScoreScored || got.Pass == nil || *got.Pass != pass {
			t.Fatalf("lt %s: %+v; want pass %v", limit, got, pass)
		}
	}
}

// Past the event retention, a pass whose reviewer was briefed again counts
// each reviewer's rollups once, not every reviewer's rollups per reviewer.
func TestAgedOutUsageOfReviewersBriefedAgainIsCountedOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newTraceFixture(t, "waiting")
	started, ok := parseStoreTime(f.attempt(0).StartedAt)
	if !ok {
		t.Fatalf("attempt started %q", f.attempt(0).StartedAt)
	}
	for i, id := range []string{"ex-rev-1", "ex-rev-2"} {
		exec := f.execution(t, store.Execution{ID: id, Role: "reviewer"}, started.Add(-time.Minute), nil, nil)
		if err := f.db.AddUsageSpan(ctx, store.UsageSpan{ExecutionID: exec, StartedAt: started, Role: store.UsageRoleReviewer, LoopID: "rl-1", Pass: 1,
			AttemptID: f.attempt(0).ID}); err != nil {
			t.Fatal(err)
		}
		at := started.Add(time.Duration(i+1) * time.Second)
		if err := f.db.RecordUsageEvents(ctx, []store.UsageEvent{traceUsage(exec, "r-"+id, "model-a", at, int64(100*(i+1)), 0, ptr(int64(1)))}); err != nil {
			t.Fatal(err)
		}
	}
	f.complete(t, 0)
	if err := f.db.PruneUsage(ctx, time.Now().Add(48*time.Hour), time.Now().AddDate(-1, 0, 0)); err != nil {
		t.Fatal(err)
	}
	got := f.trace(t).Steps[0].Attempts[0]
	if got.Tokens.Value == nil || got.Tokens.Coverage.State != CoveragePartial {
		t.Fatalf("tokens = %+v; want partial, from the rollups", got.Tokens)
	}
	if got.Tokens.Value.Total != 300 {
		t.Fatalf("tokens = %d; want each reviewer's once (100 + 200)", got.Tokens.Value.Total)
	}
}
