package store

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestManagedHookRunsAreReadNewestFirstPerExecution(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()

	runs, err := s.ManagedHookRuns(ctx, "ex-a", 10)
	if err != nil || len(runs) != 0 {
		t.Fatalf("ManagedHookRuns on a new database = %v, %v; want none", runs, err)
	}
	if err := s.RecordManagedHookRuns(ctx, []ManagedHookRun{
		{ExecutionID: "ex-a", TaskID: "t1", Hook: "codeeval", Event: "stop", Outcome: "block", DurationMS: 2400, Turn: 1, StopID: "s1", Feedback: "complexity 14"},
		{ExecutionID: "ex-a", TaskID: "t1", Hook: "lint", Event: "stop", Outcome: "pass", DurationMS: 30, Turn: 1, StopID: "s1"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordManagedHookRuns(ctx, []ManagedHookRun{
		{ExecutionID: "ex-b", TaskID: "t2", Hook: "codeeval", Event: "stop", Outcome: "pass", Turn: 1},
		{ExecutionID: "ex-a", TaskID: "t1", Hook: "codeeval", Event: "stop", Outcome: "pass", DurationMS: 2100, Turn: 2, StopID: "s2"},
	}); err != nil {
		t.Fatal(err)
	}
	runs, err = s.ManagedHookRuns(ctx, "ex-a", 10)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, run := range runs {
		got = append(got, fmt.Sprintf("%s:%s:%d", run.Hook, run.Outcome, run.Turn))
		if run.RecordedAt.IsZero() || run.ExecutionID != "ex-a" || run.TaskID != "t1" {
			t.Fatalf("run %+v", run)
		}
	}
	if want := "[codeeval:pass:2 lint:pass:1 codeeval:block:1]"; fmt.Sprint(got) != want {
		t.Fatalf("runs = %v, want %s", got, want)
	}
	if runs[2].Feedback != "complexity 14" || runs[2].DurationMS != 2400 || runs[2].StopID != "s1" || runs[2].Event != "stop" {
		t.Fatalf("the block read back as %+v", runs[2])
	}
	if limited, _ := s.ManagedHookRuns(ctx, "ex-a", 1); len(limited) != 1 || limited[0].Turn != 2 {
		t.Fatalf("limit 1 = %+v", limited)
	}
}

func TestManagedHookRunsKeepTheNewestPerExecution(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	if err := s.RecordManagedHookRuns(ctx, []ManagedHookRun{{ExecutionID: "ex-other", TaskID: "t", Hook: "h", Event: "stop", Outcome: "pass"}}); err != nil {
		t.Fatal(err)
	}
	for batch := range 25 {
		var runs []ManagedHookRun
		for i := range 10 {
			runs = append(runs, ManagedHookRun{ExecutionID: "ex-busy", TaskID: "t", Hook: "h", Event: "stop", Outcome: "pass", Turn: batch*10 + i})
		}
		if err := s.RecordManagedHookRuns(ctx, runs); err != nil {
			t.Fatal(err)
		}
	}
	runs, err := s.ManagedHookRuns(ctx, "ex-busy", 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != ManagedHookRunsPerExecution {
		t.Fatalf("kept %d runs, want %d", len(runs), ManagedHookRunsPerExecution)
	}
	if runs[0].Turn != 249 || runs[len(runs)-1].Turn != 250-ManagedHookRunsPerExecution {
		t.Fatalf("kept turns %d..%d, want the newest", runs[len(runs)-1].Turn, runs[0].Turn)
	}
	if other, _ := s.ManagedHookRuns(ctx, "ex-other", 10); len(other) != 1 {
		t.Fatalf("another execution's run was dropped: %v", other)
	}
}

// A replay of reports whose runs retention already dropped records nothing
// again (review f-582ab0ef, pass 2).
func TestAReplayedReportStaysRecordedOnceAfterRetention(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	report := func(turn int) []ManagedHookRun {
		id := fmt.Sprintf("r-%d", turn)
		return []ManagedHookRun{
			{ExecutionID: "ex", TaskID: "t", Hook: "a", Event: "stop", Outcome: "pass", Turn: turn, ReportID: id, Seq: 0},
			{ExecutionID: "ex", TaskID: "t", Hook: "b", Event: "stop", Outcome: "pass", Turn: turn, ReportID: id, Seq: 1},
		}
	}
	var batch []ManagedHookRun
	for turn := 1; turn <= 101; turn++ {
		batch = append(batch, report(turn)...)
	}
	if err := s.RecordManagedHookRuns(ctx, batch); err != nil {
		t.Fatal(err)
	}
	// The acknowledgement was lost: every report comes again, with a new one.
	if err := s.RecordManagedHookRuns(ctx, append(batch, report(102)...)); err != nil {
		t.Fatal(err)
	}
	runs, err := s.ManagedHookRuns(ctx, "ex", 1000)
	if err != nil || len(runs) != ManagedHookRunsPerExecution {
		t.Fatalf("kept %d runs (%v)", len(runs), err)
	}
	for i, want := range []int{102, 102, 101, 101} {
		if runs[i].Turn != want {
			t.Fatalf("run %d is turn %d, want %d", i, runs[i].Turn, want)
		}
	}
	if oldest := runs[len(runs)-1].Turn; oldest != 3 {
		t.Fatalf("oldest kept turn %d, want 3", oldest)
	}
}

func TestAPendingStopPairsOnceWhicheverSideComesFirst(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	deadline := time.Now().Add(time.Minute)
	for _, first := range []string{PendingStopState, PendingStopRunner} {
		second := PendingStopRunner
		if first == PendingStopRunner {
			second = PendingStopState
		}
		stop := "stop-" + first
		got, err := s.PairPendingStop(ctx, PendingStop{ExecutionID: "ex", StopID: stop, Side: first, Outcome: outcomeOf(first), Deadline: deadline})
		if err != nil || !got.First || got.Other != nil {
			t.Fatalf("%s first: %+v, %v", first, got, err)
		}
		if again, _ := s.PairPendingStop(ctx, PendingStop{ExecutionID: "ex", StopID: stop, Side: first, Deadline: deadline}); again.First || again.Other != nil {
			t.Fatalf("%s repeated: %+v, want nothing", first, again)
		}
		got, err = s.PairPendingStop(ctx, PendingStop{ExecutionID: "ex", StopID: stop, Side: second, Outcome: outcomeOf(second), Deadline: deadline})
		if err != nil || got.First || got.Other == nil || got.Other.Side != first || got.Other.Outcome != outcomeOf(first) {
			t.Fatalf("%s second: %+v, %v", second, got, err)
		}
		if again, _ := s.PairPendingStop(ctx, PendingStop{ExecutionID: "ex", StopID: stop, Side: second, Deadline: deadline}); again.First || again.Other != nil {
			t.Fatalf("%s after pairing: %+v, want nothing", second, again)
		}
	}
}

func outcomeOf(side string) string {
	if side == PendingStopRunner {
		return "block"
	}
	return ""
}
