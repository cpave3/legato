package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

var stallNow = time.Date(2026, 11, 30, 5, 0, 0, 0, time.UTC)

func runningSession(t *testing.T, s *Store) *AgentSession {
	t.Helper()
	ctx := context.Background()
	if err := s.CreateTask(ctx, Task{ID: "card", Title: "card", Status: "Doing"}); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertAgentSession(ctx, AgentSession{TaskID: "card", Slot: "main", TmuxSession: "legato-card", AgentKind: "claude-code", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	session, err := s.GetAgentSessionByTaskID(ctx, "card")
	if err != nil {
		t.Fatal(err)
	}
	return session
}

// A tool call is written at most every 30 seconds; a call that starts or
// ends to run, at once.
func TestToolCallsAreWrittenAtMostEvery30Seconds(t *testing.T) {
	t.Parallel()
	s, ctx := newTestStore(t), context.Background()
	id := runningSession(t, s).ID
	for _, tc := range []struct {
		at, since int // seconds; since 0 for none
		last      int
	}{{0, 0, 0}, {30, 0, 0}, {31, 0, 31}, {40, 40, 40}, {41, 40, 40}, {45, 0, 45}, {50, 0, 45}} {
		var since time.Time
		if tc.since > 0 {
			since = stallNow.Add(time.Duration(tc.since) * time.Second)
		}
		if err := s.RecordAgentTool(ctx, id, stallNow.Add(time.Duration(tc.at)*time.Second), since); err != nil {
			t.Fatal(err)
		}
		got, err := s.GetAgentSessionByTaskID(ctx, "card")
		if err != nil {
			t.Fatal(err)
		}
		if want := stallNow.Add(time.Duration(tc.last) * time.Second).Format(time.RFC3339); got.LastToolAt != want || (got.ToolSince != "") != (tc.since > 0) {
			t.Fatalf("at %ds: last %s, running since %q; want %s", tc.at, got.LastToolAt, got.ToolSince, want)
		}
	}
}

// An activity that stays as it is keeps since when.
func TestActivityAtIsWhenItChanged(t *testing.T) {
	t.Parallel()
	s, ctx := newTestStore(t), context.Background()
	id := runningSession(t, s).ID
	if err := s.SetAgentHookState(ctx, id, ActivityWorking, nil, HookSourcePlugin); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE agent_sessions SET activity_at = 'then' WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		activity string
		kept     bool
	}{{ActivityWorking, true}, {"", false}} {
		if err := s.SetAgentHookState(ctx, id, tc.activity, nil, HookSourcePlugin); err != nil {
			t.Fatal(err)
		}
		if got, err := s.GetAgentSessionByTaskID(ctx, "card"); err != nil || (got.ActivityAt == "then") != tc.kept {
			t.Fatalf("set to %q: %v, activity at %q", tc.activity, err, got.ActivityAt)
		}
	}
}

// Of two acts at once about a stall, one is kept, with one line in the log;
// one undone leaves nothing.
func TestAStallActIsKeptOnce(t *testing.T) {
	t.Parallel()
	s, ctx := newTestStore(t), context.Background()
	act := WorkStallAct{TaskID: "card", StallKey: "k", Kind: WorkStallNudge, Act: "message_agent", At: stallNow.Format(time.RFC3339)}
	line := WorkStateChange{TaskID: "card", Reason: "Nudged", Cause: "nudge by operator", At: act.At}
	id, err := s.AddWorkStallAct(ctx, act, time.Time{}, line)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddWorkStallAct(ctx, act, time.Time{}, line); !errors.Is(err, ErrConflict) {
		t.Fatalf("a second at once: %v", err)
	}
	if err := s.UndoWorkStallAct(ctx, id, line); err != nil {
		t.Fatal(err)
	}
	acts, _ := s.ListWorkStallActs(ctx, []string{"card"})
	log, _ := s.ListWorkStateLog(ctx, "card", 10)
	if len(acts) != 0 || len(log) != 0 {
		t.Fatalf("undone: acts %+v, log %+v", acts, log)
	}
}

// The newest 20 runs of each check are kept, each once.
func TestTheLast20RunsOfACheckAreKept(t *testing.T) {
	t.Parallel()
	s, ctx := newTestStore(t), context.Background()
	for i := range 25 {
		run := CheckRun{Repo: "Acme/Widget", Name: "go", RunID: int64(i + 1), Seconds: int64(i), CompletedAt: stallNow.Add(time.Duration(i) * time.Minute).Format(time.RFC3339)}
		if err := s.RecordCheckRuns(ctx, []CheckRun{run, run}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.CheckRunSeconds(ctx, "acme/widget")
	if err != nil || len(got["go"]) != 20 || slices.Min(got["go"]) != 5 || slices.Max(got["go"]) != 24 {
		t.Fatalf("%v %v", got, err)
	}
}
