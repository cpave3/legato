package store

import (
	"context"
	"strings"
	"testing"
	"time"
)

func seedExecutionActivity(t *testing.T, s *Store, executionID, taskID, state, dir string, start, end time.Time) {
	t.Helper()
	if err := s.CreateExecution(context.Background(), executionAt(executionID, taskID, start)); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordExecutionActivityAt(context.Background(), executionID, state, dir, start); err != nil {
		t.Fatal(err)
	}
	if err := s.TerminalizeExecutionAt(context.Background(), executionID, ExecutionSucceeded, end); err != nil {
		t.Fatal(err)
	}
}

func TestGetStateDurationsBatchUsesAttributedExecutions(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	start := time.Now().UTC().Add(-10 * time.Minute)
	seedExecutionActivity(t, s, "exec-1", "task-1", ActivityWorking, "/repo/one", start, start.Add(3*time.Minute))
	seedExecutionActivity(t, s, "exec-2", "task-1", ActivityWaiting, "/repo/two", start.Add(3*time.Minute), start.Add(5*time.Minute))
	seedExecutionActivity(t, s, "exec-3", "task-2", ActivityWorking, "/repo/other", start, start.Add(time.Minute))

	got, err := s.GetStateDurationsBatch(context.Background(), []string{"task-1", "task-2", "missing"})
	if err != nil {
		t.Fatal(err)
	}
	if got["task-1"][ActivityWorking] != 3*time.Minute || got["task-1"][ActivityWaiting] != 2*time.Minute {
		t.Fatalf("task-1 durations = %#v", got["task-1"])
	}
	if got["task-2"][ActivityWorking] != time.Minute {
		t.Fatalf("task-2 durations = %#v", got["task-2"])
	}
	if got["missing"] != nil {
		t.Fatalf("missing durations = %#v", got["missing"])
	}
}

func TestGetStateDurationsBatchEmpty(t *testing.T) {
	t.Parallel()
	got, err := newTestStore(t).GetStateDurationsBatch(context.Background(), nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("durations=%#v err=%v", got, err)
	}
}

func TestLatestTaskWorkingDirUsesNewestExecutionActivity(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	start := time.Now().UTC().Add(-10 * time.Minute)
	seedExecutionActivity(t, s, "exec-1", "task-1", ActivityWorking, "/repo/old", start, start.Add(time.Minute))
	seedExecutionActivity(t, s, "exec-2", "task-1", ActivityWorking, "/repo/new", start.Add(2*time.Minute), start.Add(3*time.Minute))
	got, err := s.LatestTaskWorkingDir(context.Background(), "task-1")
	if err != nil || got != "/repo/new" {
		t.Fatalf("dir=%q err=%v", got, err)
	}
}

func TestGetStateTimelineGivesErrorTiePrecedence(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	now := time.Now().UTC()
	start := now.Add(-90 * time.Second)
	end := now.Add(-30 * time.Second)
	seedExecutionActivity(t, s, "exec-working", "task-error", ActivityWorking, "", start, end)
	seedExecutionActivity(t, s, "exec-error", "task-error", ActivityError, "", start, end)

	got, err := s.GetStateTimeline(context.Background(), "task-error", 2*time.Minute, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != ActivityError {
		t.Fatalf("timeline = %#v, want [error]", got)
	}
}

func TestGetStateTimelineUsesExecutionBoundedActivity(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	now := time.Now().UTC()
	seedExecutionActivity(t, s, "exec-1", "task-1", ActivityWorking, "", now.Add(-6*time.Minute), now.Add(-4*time.Minute))
	seedExecutionActivity(t, s, "exec-2", "task-1", ActivityWaiting, "", now.Add(-4*time.Minute), now.Add(-2*time.Minute))
	got, err := s.GetStateTimeline(context.Background(), "task-1", 6*time.Minute, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0] != ActivityWorking || got[1] != ActivityWaiting || got[2] != "" {
		t.Fatalf("timeline = %#v", got)
	}
}

// seedSlotActivity records one execution of a task's slot with one activity.
func seedSlotActivity(t *testing.T, s *Store, executionID, taskID, slot, state string, start, end time.Time) {
	t.Helper()
	execution := executionAt(executionID, taskID, start)
	execution.Slot = slot
	if err := s.CreateExecution(context.Background(), execution); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordExecutionActivityAt(context.Background(), executionID, state, "", start); err != nil {
		t.Fatal(err)
	}
	if err := s.TerminalizeExecutionAt(context.Background(), executionID, ExecutionSucceeded, end); err != nil {
		t.Fatal(err)
	}
}

// LEG-1052: a card's reviewer slot is an agent of its own. Its time and
// timeline are its executions', and the main slot's leave them out.
func TestAgentStateDurationsAndTimelineAreTheSlots(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	seedSlotActivity(t, s, "exec-main", "task-1", "", ActivityWorking, now.Add(-6*time.Minute), now.Add(-4*time.Minute))
	seedSlotActivity(t, s, "exec-reviewer", "task-1", "reviewer", ActivityWorking, now.Add(-3*time.Minute), now.Add(-30*time.Second))

	main, reviewer := AgentPlace{TaskID: "task-1", Slot: SlotMain}, AgentPlace{TaskID: "task-1", Slot: "reviewer"}
	got, err := s.GetAgentStateDurationsBatch(ctx, []AgentPlace{main, reviewer, {TaskID: "task-1", Slot: "triage"}})
	if err != nil {
		t.Fatal(err)
	}
	if got[main][ActivityWorking] != 2*time.Minute {
		t.Fatalf("main durations = %#v, want 2m working", got[main])
	}
	if got[reviewer][ActivityWorking] != 150*time.Second {
		t.Fatalf("reviewer durations = %#v, want 2m30s working", got[reviewer])
	}
	if len(got) != 2 {
		t.Fatalf("durations = %#v, want only main and reviewer", got)
	}

	timeline, err := s.GetAgentStateTimeline(ctx, reviewer, 6*time.Minute, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(timeline) != 3 || timeline[0] != "" || timeline[1] != ActivityWorking || timeline[2] != ActivityWorking {
		t.Fatalf("reviewer timeline = %#v", timeline)
	}
	timeline, err = s.GetAgentStateTimeline(ctx, main, 6*time.Minute, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(timeline) != 3 || timeline[0] != ActivityWorking || timeline[1] != "" || timeline[2] != "" {
		t.Fatalf("main timeline = %#v", timeline)
	}

	// The card's own totals still count every slot.
	card, err := s.GetStateDurationsBatch(ctx, []string{"task-1"})
	if err != nil {
		t.Fatal(err)
	}
	if card["task-1"][ActivityWorking] != 270*time.Second {
		t.Fatalf("card durations = %#v, want 4m30s working", card["task-1"])
	}
}

// An agent row is read on every agent list refresh, so its queries find the
// slot's executions by index, never by reading every execution or activity
// (LEG-1052 review).
func TestAgentStateQueriesUseIndexes(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	durations, durationArgs, err := agentStateDurationsQuery([]string{"task-1", "task-2"})
	if err != nil {
		t.Fatal(err)
	}
	for name, q := range map[string]struct {
		sql  string
		args []any
	}{
		"durations": {durations, durationArgs},
		"timeline":  {stateTimelineQuery(agentPlaceWhere), []any{"task-1", "task-1", "reviewer", "2026-12-10 00:00:00", "2026-12-10 00:00:00"}},
	} {
		rows, err := s.db.QueryxContext(ctx, "EXPLAIN QUERY PLAN "+s.db.Rebind(q.sql), q.args...)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		rows.Close()
		for _, step := range plan {
			if strings.HasPrefix(step, "SCAN ") {
				t.Errorf("%s scans a table: %q", name, plan)
			}
		}
	}
}

// An execution from before execution_task_id was recorded is its task's
// main agent's.
func TestAgentStateDurationsReadAnExecutionWithoutItsOwnTask(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	execution := executionAt("exec-old", "task-1", now.Add(-3*time.Minute))
	execution.ExecutionTaskID = ""
	if err := s.CreateExecution(ctx, execution); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordExecutionActivityAt(ctx, "exec-old", ActivityWorking, "", now.Add(-3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := s.TerminalizeExecutionAt(ctx, "exec-old", ExecutionSucceeded, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	main := AgentPlace{TaskID: "task-1", Slot: SlotMain}
	got, err := s.GetAgentStateDurationsBatch(ctx, []AgentPlace{main})
	if err != nil {
		t.Fatal(err)
	}
	if got[main][ActivityWorking] != 2*time.Minute {
		t.Fatalf("durations = %#v, want 2m working", got)
	}
	timeline, err := s.GetAgentStateTimeline(ctx, main, 4*time.Minute, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(timeline) != 2 || timeline[0] != ActivityWorking {
		t.Fatalf("timeline = %#v", timeline)
	}
}
