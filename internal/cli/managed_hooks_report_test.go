package cli_test

import (
	"context"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/cli"
)

// The state seam for managed hook runs (LEG-699): the runner's report through
// the real broker handler into SQLite.

func TestTheBrokerRecordsAManagedHooksReportForItsOwnExecution(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedColumns(t, s)
	execID, token := brokerSession(t, s, "abc123")
	h := cli.NewBrokerHandler(s, cli.BrokerDeps{})
	ctx := context.Background()

	report := cli.ManagedHooksReport{
		TaskID: "abc123", ExecutionID: execID, Tool: "claude-code", Event: "stop", Turn: 3, StopID: "stop-1",
		Runs: []cli.ManagedHookRun{
			{Hook: "codeeval", Event: "stop", Outcome: cli.ManagedHookBlock, DurationMS: 2400, Turn: 3, StopID: "stop-1", Feedback: "complexity 14 in Parse"},
			{Hook: "lint", Event: "stop", Outcome: cli.ManagedHookPass, DurationMS: 40, Turn: 3, StopID: "stop-1"},
		},
	}
	if _, err := call(h, token, cli.ManagedHooksOp, report); err != nil {
		t.Fatal(err)
	}
	runs, err := s.ManagedHookRuns(ctx, execID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 {
		t.Fatalf("recorded %d runs, want 2: %+v", len(runs), runs)
	}
	block := runs[1]
	if block.Hook != "codeeval" || block.Outcome != "block" || block.DurationMS != 2400 || block.Turn != 3 || block.StopID != "stop-1" ||
		block.Feedback != "complexity 14 in Parse" || block.TaskID != "abc123" || block.Event != "stop" {
		t.Fatalf("the block was recorded as %+v", block)
	}
}

func TestTheBrokerRefusesAManagedHooksReportForAnotherSession(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedColumns(t, s)
	execID, token := brokerSession(t, s, "abc123")
	otherExec, _ := brokerSession(t, s, "other1")
	h := cli.NewBrokerHandler(s, cli.BrokerDeps{})
	ctx := context.Background()
	run := cli.ManagedHookRun{Hook: "codeeval", Event: "stop", Outcome: cli.ManagedHookPass, Turn: 1}

	for name, report := range map[string]cli.ManagedHooksReport{
		"another task":      {TaskID: "other1", ExecutionID: execID, Event: "stop", Runs: []cli.ManagedHookRun{run}},
		"another execution": {TaskID: "abc123", ExecutionID: otherExec, Event: "stop", Runs: []cli.ManagedHookRun{run}},
		"an earlier report of another execution": {TaskID: "abc123", ExecutionID: execID, Event: "stop", Runs: []cli.ManagedHookRun{run},
			Earlier: []cli.ManagedHooksReport{{TaskID: "abc123", ExecutionID: otherExec, Event: "stop", Runs: []cli.ManagedHookRun{run}}}},
	} {
		if _, err := call(h, token, cli.ManagedHooksOp, report); code(err) != "forbidden" {
			t.Fatalf("%s: %v, want forbidden", name, err)
		}
	}
	for _, exec := range []string{execID, otherExec} {
		if runs, _ := s.ManagedHookRuns(ctx, exec, 10); len(runs) != 0 {
			t.Fatalf("%s has runs after refusals: %+v", exec, runs)
		}
	}
}

func TestTheBrokerRefusesAManagedHookOutcomeOnlyTheHostRecords(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedColumns(t, s)
	execID, token := brokerSession(t, s, "abc123")
	h := cli.NewBrokerHandler(s, cli.BrokerDeps{})
	for _, outcome := range []string{"unreported", "skipped:step-complete", "passed", ""} {
		report := cli.ManagedHooksReport{Event: "stop", Runs: []cli.ManagedHookRun{{Hook: "codeeval", Event: "stop", Outcome: outcome}}}
		if _, err := call(h, token, cli.ManagedHooksOp, report); code(err) != "bad_request" {
			t.Fatalf("outcome %q: %v, want bad_request", outcome, err)
		}
	}
	if runs, _ := s.ManagedHookRuns(context.Background(), execID, 10); len(runs) != 0 {
		t.Fatalf("runs recorded: %+v", runs)
	}
}

func TestTheBrokerRecordsEarlierManagedHooksReportsFirst(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedColumns(t, s)
	execID, token := brokerSession(t, s, "abc123")
	h := cli.NewBrokerHandler(s, cli.BrokerDeps{})
	long := strings.Repeat("x", 5000)
	report := cli.ManagedHooksReport{
		Event: "stop", Turn: 2, Runs: []cli.ManagedHookRun{{Hook: "codeeval", Event: "stop", Outcome: cli.ManagedHookPass, Turn: 2}},
		Earlier: []cli.ManagedHooksReport{
			{Event: "canary", Runs: []cli.ManagedHookRun{{Event: "canary", Outcome: cli.ManagedHookCanary}}},
			{Event: "stop", Turn: 1, Runs: []cli.ManagedHookRun{{Hook: "codeeval", Event: "stop", Outcome: cli.ManagedHookBlock, Turn: 1, Feedback: long}}},
		},
	}
	if _, err := call(h, token, cli.ManagedHooksOp, report); err != nil {
		t.Fatal(err)
	}
	runs, err := s.ManagedHookRuns(context.Background(), execID, 10)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, run := range runs {
		got = append(got, run.Event+":"+run.Outcome)
	}
	if strings.Join(got, " ") != "stop:pass stop:block canary:canary" {
		t.Fatalf("runs newest first = %v", got)
	}
	if n := len([]rune(runs[1].Feedback)); n > cli.ManagedHookFeedbackExcerpt {
		t.Fatalf("feedback kept at %d characters", n)
	}
}

// A report the host recorded but whose answer the runner missed comes back
// in the next call's earlier: its runs are recorded once (review f-582ab0ef).
func TestTheBrokerRecordsAReplayedReportOnce(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	seedColumns(t, s)
	execID, token := brokerSession(t, s, "abc123")
	h := cli.NewBrokerHandler(s, cli.BrokerDeps{})
	first := cli.ManagedHooksReport{ReportID: "r-1", Event: "stop", Turn: 1, Runs: []cli.ManagedHookRun{
		{Hook: "codeeval", Event: "stop", Outcome: cli.ManagedHookFailed, Turn: 1},
		{Hook: "lint", Event: "stop", Outcome: cli.ManagedHookPass, Turn: 1},
	}}
	if _, err := call(h, token, cli.ManagedHooksOp, first); err != nil {
		t.Fatal(err)
	}
	next := cli.ManagedHooksReport{ReportID: "r-2", Event: "stop", Turn: 2, Earlier: []cli.ManagedHooksReport{first},
		Runs: []cli.ManagedHookRun{{Hook: "codeeval", Event: "stop", Outcome: cli.ManagedHookFailed, Turn: 2}}}
	for range 2 {
		if _, err := call(h, token, cli.ManagedHooksOp, next); err != nil {
			t.Fatal(err)
		}
	}
	runs, err := s.ManagedHookRuns(context.Background(), execID, 10)
	if err != nil || len(runs) != 3 {
		t.Fatalf("runs = %+v (%v), want 3: two from r-1, one from r-2", runs, err)
	}
}
