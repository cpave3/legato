package store

import (
	"context"
	"testing"
	"time"
)

var usageBase = time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)

func usageExecution(t *testing.T, s *Store, e Execution) {
	t.Helper()
	e.Status, e.StartedAt = ExecutionRunning, usageBase
	if e.Kind == "" {
		e.Kind = ExecutionInteractive
	}
	if err := s.CreateExecution(context.Background(), e); err != nil {
		t.Fatal(err)
	}
}

func usageEvent(exec, id string, at time.Time, input, output int64) UsageEvent {
	cost := input + output
	return UsageEvent{ExecutionID: exec, At: at, Tool: "claude-code", Model: "claude-opus-5-5", RequestID: id,
		InputTokens: input, OutputTokens: output, CostMicroUSD: &cost}
}

func recordUsage(t *testing.T, s *Store, events ...UsageEvent) {
	t.Helper()
	if err := s.RecordUsageEvents(context.Background(), events); err != nil {
		t.Fatal(err)
	}
}

func usageRows(t *testing.T, s *Store) []UsageSum {
	t.Helper()
	rows, err := s.QueryUsage(context.Background(), usageBase.AddDate(-2, 0, 0), usageBase.AddDate(1, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestAUsageEventIsCountedOnceHoweverOftenItIsRecorded(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	usageExecution(t, s, Execution{ID: "ex-1"})
	at := usageBase.Add(time.Minute)
	recordUsage(t, s, usageEvent("ex-1", "msg_1", at, 10, 2))
	recordUsage(t, s, usageEvent("ex-1", "msg_1", at, 10, 7)) // the rest of a partly written answer
	recordUsage(t, s, usageEvent("ex-1", "msg_1", at, 10, 3)) // an older line of it read again
	rows := usageRows(t, s)
	if len(rows) != 1 || rows[0].Requests != 1 || rows[0].OutputTokens != 7 || rows[0].CostMicroUSD != 17 {
		t.Fatalf("rows = %+v, want one request with its largest output and that cost", rows)
	}
}

func TestAnExecutionKeepsTheAttributionOfTheSpanAnEventFallsIn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newTestStore(t)
	usageExecution(t, s, Execution{ID: "ex-1"})
	for _, span := range []UsageSpan{
		{ExecutionID: "ex-1", StartedAt: usageBase, Role: UsageRoleAuthor, TaskID: "t1", StepPath: "build"},
		{ExecutionID: "ex-1", StartedAt: usageBase.Add(time.Hour), Role: UsageRoleSteward, TaskID: "t1", StepPath: "steward/0/watch"},
	} {
		if err := s.AddUsageSpan(ctx, span); err != nil {
			t.Fatal(err)
		}
	}
	// Recorded late and out of order, as a transcript read after a restart is.
	recordUsage(t, s, usageEvent("ex-1", "b", usageBase.Add(2*time.Hour), 5, 0), usageEvent("ex-1", "a", usageBase.Add(time.Minute), 3, 0))
	spans, err := s.UsageSpans(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	for _, row := range usageRows(t, s) {
		got[spans[row.SpanID].StepPath] += row.InputTokens
	}
	if got["build"] != 3 || got["steward/0/watch"] != 5 {
		t.Fatalf("tokens by step = %v", got)
	}
}

// An execution from before Legato recorded spans (or one whose spawn could
// not) still has what the store knows of it.
func TestAnExecutionWithoutASpanIsAttributedFromWhatTheStoreKnows(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newTestStore(t)
	if _, err := s.db.Exec(`INSERT INTO tasks (id, title, status, provider, remote_id, created_at, updated_at) VALUES ('t1', 'Build it', 'Doing', 'burnlite', 'LEG-9', datetime('now'), datetime('now'))`); err != nil {
		t.Fatal(err)
	}
	usageExecution(t, s, Execution{ID: "ex-old", TaskID: "t1", ExecutionTaskID: "t1", AgentKind: "chimera"})
	recordUsage(t, s, usageEvent("ex-old", "x", usageBase.Add(time.Minute), 1, 1))
	spans, err := s.UsageSpans(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(spans) != 1 {
		t.Fatalf("spans = %+v", spans)
	}
	for _, span := range spans {
		if span.TaskKey != "LEG-9" || span.TaskTitle != "Build it" || span.Role != UsageRoleAuthor || span.Tool != "chimera" {
			t.Fatalf("span = %+v", span)
		}
	}
}

func TestOldUsageIsKeptAsDailyRollupsThenDropped(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newTestStore(t)
	usageExecution(t, s, Execution{ID: "ex-1"})
	recordUsage(t, s,
		usageEvent("ex-1", "old-a", usageBase.AddDate(0, 0, -100), 10, 1),
		usageEvent("ex-1", "old-b", usageBase.AddDate(0, 0, -100).Add(time.Minute), 10, 1),
		usageEvent("ex-1", "ancient", usageBase.AddDate(0, 0, -400), 99, 9),
		usageEvent("ex-1", "new", usageBase, 5, 5))
	events, days := usageBase.AddDate(0, 0, -90), usageBase.AddDate(0, 0, -365)
	for range 2 { // pruning again changes nothing
		if err := s.PruneUsage(ctx, events, days); err != nil {
			t.Fatal(err)
		}
	}
	var requests int
	var input int64
	for _, row := range usageRows(t, s) {
		requests += row.Requests
		input += row.InputTokens
	}
	if requests != 3 || input != 25 {
		t.Fatalf("requests = %d, input = %d; want the two old requests summed and the new one", requests, input)
	}
	// A transcript read from its start again does not bring the pruned back.
	recordUsage(t, s, usageEvent("ex-1", "old-a", usageBase.AddDate(0, 0, -100), 10, 1))
	if err := s.PruneUsage(ctx, events, days); err != nil {
		t.Fatal(err)
	}
	requests = 0
	for _, row := range usageRows(t, s) {
		requests += row.Requests
	}
	if requests != 3 {
		t.Fatalf("requests = %d after a pruned event was recorded again", requests)
	}
}
