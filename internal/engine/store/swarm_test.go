package store

import (
	"context"
	"reflect"
	"testing"
)

func TestMarshalScopeGlobsRoundTrip(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   []string
	}{
		{"empty", []string{}},
		{"nil", nil},
		{"single", []string{"api/**"}},
		{"multi", []string{"api/**", "go.mod"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := MarshalScopeGlobs(tc.in)
			if err != nil {
				t.Fatal(err)
			}
			got, err := ParseScopeGlobs(raw)
			if err != nil {
				t.Fatal(err)
			}
			want := tc.in
			if want == nil {
				want = []string{}
			}
			if got == nil {
				got = []string{}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("roundtrip = %v, want %v", got, want)
			}
		})
	}
}

func TestParseScopeGlobsInvalidJSON(t *testing.T) {
	t.Parallel()
	if _, err := ParseScopeGlobs("not json"); err == nil {
		t.Fatal("expected parse error, got nil")
	}
}

func TestSwarmSubtasksTableExists(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	var tables []string
	err := s.db.Select(&tables, "SELECT name FROM sqlite_master WHERE type='table' AND name='swarm_subtasks'")
	if err != nil {
		t.Fatal(err)
	}
	if len(tables) != 1 {
		t.Fatal("swarm_subtasks table missing")
	}
}

func TestCreateAndGetSubtask(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "parent-1")

	scope, _ := MarshalScopeGlobs([]string{"api/**", "go.mod"})
	st := Subtask{
		ID:           "sub-1",
		ParentTaskID: "parent-1",
		Title:        "API",
		Description:  "Build the API",
		ScopeGlobs:   scope,
		Role:         "builder",
		Status:       "queued",
	}
	if err := s.CreateSubtask(ctx, st); err != nil {
		t.Fatal(err)
	}

	got, err := s.GetSubtask(ctx, "sub-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "API" {
		t.Errorf("Title = %q, want API", got.Title)
	}
	if got.Status != "queued" {
		t.Errorf("Status = %q, want queued", got.Status)
	}
	globs, err := ParseScopeGlobs(got.ScopeGlobs)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(globs, []string{"api/**", "go.mod"}) {
		t.Errorf("globs = %v, want [api/** go.mod]", globs)
	}
}

func TestListSubtasksByParent(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "parent-1")
	createTestTask(t, s, "parent-2")

	for _, st := range []Subtask{
		{ID: "a", ParentTaskID: "parent-1", Title: "A", Role: "builder", Status: "queued", ScopeGlobs: "[]"},
		{ID: "b", ParentTaskID: "parent-1", Title: "B", Role: "builder", Status: "queued", ScopeGlobs: "[]"},
		{ID: "c", ParentTaskID: "parent-2", Title: "C", Role: "builder", Status: "queued", ScopeGlobs: "[]"},
	} {
		if err := s.CreateSubtask(ctx, st); err != nil {
			t.Fatal(err)
		}
	}

	got, err := s.ListSubtasksByParent(ctx, "parent-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Errorf("len = %d, want 2", len(got))
	}
}

func TestUpdateSubtaskStatusTransitions(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "parent-1")

	st := Subtask{ID: "sub-1", ParentTaskID: "parent-1", Title: "x", Role: "builder", Status: "queued", ScopeGlobs: "[]"}
	if err := s.CreateSubtask(ctx, st); err != nil {
		t.Fatal(err)
	}

	if err := s.SetSubtaskDispatched(ctx, "sub-1"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetSubtask(ctx, "sub-1")
	if got.Status != "dispatched" {
		t.Fatalf("status = %q, want dispatched", got.Status)
	}
	if got.DispatchedAt == nil {
		t.Error("dispatched_at should be set after SetSubtaskDispatched")
	}

	if err := s.UpdateSubtaskStatus(ctx, "sub-1", "in_progress"); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetSubtask(ctx, "sub-1")
	if got.Status != "in_progress" {
		t.Fatalf("status = %q, want in_progress", got.Status)
	}
	if got.StartedAt == nil {
		t.Error("started_at should be set on transition to in_progress")
	}

	if err := s.UpdateSubtaskStatus(ctx, "sub-1", "reporting"); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetSubtask(ctx, "sub-1")
	if got.Status != "reporting" {
		t.Fatalf("status = %q, want reporting", got.Status)
	}

	if err := s.UpdateSubtaskStatus(ctx, "sub-1", "done"); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetSubtask(ctx, "sub-1")
	if got.Status != "done" {
		t.Fatalf("status = %q", got.Status)
	}
	if got.CompletedAt == nil {
		t.Error("completed_at should be set on transition to done")
	}
}

func TestUpdateSubtaskStatusCancelledSetsCompletedAt(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "parent-1")
	st := Subtask{ID: "sub-1", ParentTaskID: "parent-1", Title: "x", Role: "builder", Status: "queued", ScopeGlobs: "[]"}
	if err := s.CreateSubtask(ctx, st); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateSubtaskStatus(ctx, "sub-1", "cancelled"); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetSubtask(ctx, "sub-1")
	if got.Status != "cancelled" {
		t.Fatalf("status = %q, want cancelled", got.Status)
	}
	if got.CompletedAt == nil {
		t.Error("completed_at should be set on transition to cancelled")
	}
}

func TestUpdateSubtaskStatusNotFound(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	if err := s.UpdateSubtaskStatus(ctx, "nope", "in_progress"); err != ErrNotFound {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestSetSubtaskDispatchedNotFound(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	if err := s.SetSubtaskDispatched(ctx, "nope"); err != ErrNotFound {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestCreateSubtaskPersistsAgentKindAndPrompt(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "parent-1")
	st := Subtask{
		ID: "sub-1", ParentTaskID: "parent-1", Title: "API", Role: "backend",
		AgentKind: "claude-code", Prompt: "do the thing", ScopeGlobs: "[\"api/**\"]",
	}
	if err := s.CreateSubtask(ctx, st); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetSubtask(ctx, "sub-1")
	if got.AgentKind != "claude-code" {
		t.Errorf("AgentKind = %q", got.AgentKind)
	}
	if got.Prompt != "do the thing" {
		t.Errorf("Prompt = %q", got.Prompt)
	}
	if got.Status != "queued" {
		t.Errorf("Status default = %q, want queued", got.Status)
	}
}

func TestCreateSubtaskPersistsTier(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "parent-1")
	st := Subtask{
		ID: "sub-tier", ParentTaskID: "parent-1", Title: "API", Role: "backend",
		AgentKind: "claude-code", Tier: "small", ScopeGlobs: "[]",
	}
	if err := s.CreateSubtask(ctx, st); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetSubtask(ctx, "sub-tier")
	if err != nil {
		t.Fatal(err)
	}
	if got.Tier != "small" {
		t.Errorf("Tier = %q, want small", got.Tier)
	}
}

func TestCreateSubtaskTierDefaultsEmpty(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "parent-1")
	st := Subtask{
		ID: "sub-no-tier", ParentTaskID: "parent-1", Title: "API", Role: "backend",
		AgentKind: "claude-code", ScopeGlobs: "[]",
	}
	if err := s.CreateSubtask(ctx, st); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetSubtask(ctx, "sub-no-tier")
	if got.Tier != "" {
		t.Errorf("Tier default = %q, want empty", got.Tier)
	}
}

func TestSetTaskSwarmWorkingDir(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "parent-1")

	wd := "/home/me/projects/foo"
	if err := s.SetTaskSwarmWorkingDir(ctx, "parent-1", &wd); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetTask(ctx, "parent-1")
	if got.SwarmWorkingDir == nil || *got.SwarmWorkingDir != wd {
		t.Errorf("SwarmWorkingDir = %v, want %s", got.SwarmWorkingDir, wd)
	}

	if err := s.SetTaskSwarmWorkingDir(ctx, "parent-1", nil); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetTask(ctx, "parent-1")
	if got.SwarmWorkingDir != nil {
		t.Errorf("SwarmWorkingDir = %v, want nil", *got.SwarmWorkingDir)
	}
}

func TestSetTaskSwarmWorkingDirNotFound(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	wd := "/x"
	if err := s.SetTaskSwarmWorkingDir(context.Background(), "nope", &wd); err != ErrNotFound {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestSetSubtaskAgents(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "parent-1")
	st := Subtask{ID: "sub-1", ParentTaskID: "parent-1", Title: "x", Role: "builder", Status: "queued", ScopeGlobs: "[]"}
	if err := s.CreateSubtask(ctx, st); err != nil {
		t.Fatal(err)
	}

	id := 42
	if err := s.SetSubtaskBuilderAgent(ctx, "sub-1", &id); err != nil {
		t.Fatal(err)
	}
	id2 := 99
	if err := s.SetSubtaskReviewerAgent(ctx, "sub-1", &id2); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetSubtask(ctx, "sub-1")
	if got.BuilderAgentID == nil || *got.BuilderAgentID != 42 {
		t.Errorf("BuilderAgentID = %v, want 42", got.BuilderAgentID)
	}
	if got.ReviewerAgentID == nil || *got.ReviewerAgentID != 99 {
		t.Errorf("ReviewerAgentID = %v, want 99", got.ReviewerAgentID)
	}
}

func TestDeleteSubtask(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "parent-1")
	st := Subtask{ID: "sub-1", ParentTaskID: "parent-1", Title: "x", Role: "builder", Status: "queued", ScopeGlobs: "[]"}
	if err := s.CreateSubtask(ctx, st); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteSubtask(ctx, "sub-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSubtask(ctx, "sub-1"); err != ErrNotFound {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestAgentSessionRoleColumns(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "parent-1")
	createTestTask(t, s, "child-1")

	parentID := "parent-1"
	subtaskID := "sub-1"
	id, err := s.InsertAgentSessionReturningID(ctx, AgentSession{
		TaskID:       "child-1",
		TmuxSession:  "legato-child-1",
		Command:      "shell",
		Status:       "running",
		Role:         "builder",
		ParentTaskID: &parentID,
		SubtaskID:    &subtaskID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if id == 0 {
		t.Error("expected non-zero agent id")
	}

	got, err := s.GetAgentSessionByTaskID(ctx, "child-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Role != "builder" {
		t.Errorf("Role = %q, want builder", got.Role)
	}
	if got.ParentTaskID == nil || *got.ParentTaskID != "parent-1" {
		t.Errorf("ParentTaskID = %v, want parent-1", got.ParentTaskID)
	}
	if got.SubtaskID == nil || *got.SubtaskID != "sub-1" {
		t.Errorf("SubtaskID = %v, want sub-1", got.SubtaskID)
	}
}

// TestInsertAndListSwarmEvent verifies the inbox round-trip: insert an event,
// list unacked, see it appear with its assigned ID.
func TestInsertAndListSwarmEvent(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "parent-1")

	id, err := s.InsertSwarmEvent(ctx, SwarmEvent{
		ParentTaskID: "parent-1",
		Kind:         "progress",
		WorkerTitle:  "API",
		Payload:      "starting work",
	})
	if err != nil {
		t.Fatal(err)
	}
	if id <= 0 {
		t.Fatalf("expected positive event ID, got %d", id)
	}

	events, err := s.ListUnackedSwarmEvents(ctx, "parent-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatalf("got %d events, want 1", len(events))
	}
	if events[0].ID != id {
		t.Errorf("ID = %d, want %d", events[0].ID, id)
	}
	if events[0].Kind != "progress" {
		t.Errorf("Kind = %q, want progress", events[0].Kind)
	}
	if events[0].AckedAt != nil {
		t.Errorf("AckedAt = %v, want nil for fresh event", events[0].AckedAt)
	}
}

// TestAckSwarmEventsRemovesFromUnacked verifies acked rows disappear from the
// unacked list.
func TestAckSwarmEventsRemovesFromUnacked(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "parent-1")

	id1, _ := s.InsertSwarmEvent(ctx, SwarmEvent{ParentTaskID: "parent-1", Kind: "a", Payload: "a"})
	id2, _ := s.InsertSwarmEvent(ctx, SwarmEvent{ParentTaskID: "parent-1", Kind: "b", Payload: "b"})

	if err := s.AckSwarmEvents(ctx, []int{id1}); err != nil {
		t.Fatal(err)
	}

	events, err := s.ListUnackedSwarmEvents(ctx, "parent-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Fatalf("after ack: got %d unacked, want 1", len(events))
	}
	if events[0].ID != id2 {
		t.Errorf("remaining unacked ID = %d, want %d", events[0].ID, id2)
	}
}

// TestSwarmEventInboxIsolation verifies events for parent A don't leak into
// parent B's queue.
func TestSwarmEventInboxIsolation(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "parent-A")
	createTestTask(t, s, "parent-B")

	if _, err := s.InsertSwarmEvent(ctx, SwarmEvent{ParentTaskID: "parent-A", Kind: "x", Payload: "for A"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InsertSwarmEvent(ctx, SwarmEvent{ParentTaskID: "parent-B", Kind: "y", Payload: "for B"}); err != nil {
		t.Fatal(err)
	}

	a, _ := s.ListUnackedSwarmEvents(ctx, "parent-A")
	if len(a) != 1 || a[0].Kind != "x" {
		t.Errorf("parent-A inbox = %+v, want one event of kind x", a)
	}
	b, _ := s.ListUnackedSwarmEvents(ctx, "parent-B")
	if len(b) != 1 || b[0].Kind != "y" {
		t.Errorf("parent-B inbox = %+v, want one event of kind y", b)
	}
}

// TestAckSwarmEventsEmptyIsNoop covers the empty-slice early return.
func TestAckSwarmEventsEmptyIsNoop(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	if err := s.AckSwarmEvents(context.Background(), nil); err != nil {
		t.Fatalf("nil slice returned error: %v", err)
	}
	if err := s.AckSwarmEvents(context.Background(), []int{}); err != nil {
		t.Fatalf("empty slice returned error: %v", err)
	}
}

// TestCreateSubtaskPersistsStepIndex verifies step_index is stored.
func TestCreateSubtaskPersistsStepIndex(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "parent-1")
	st := Subtask{ID: "sub-1", ParentTaskID: "parent-1", Title: "x", Role: "builder", Status: "queued", ScopeGlobs: "[]", StepIndex: 2}
	if err := s.CreateSubtask(ctx, st); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetSubtask(ctx, "sub-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.StepIndex != 2 {
		t.Errorf("StepIndex = %d, want 2", got.StepIndex)
	}
}

// TestListSubtasksByParentAndStep filters by step index.
func TestListSubtasksByParentAndStep(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "parent-1")

	for _, st := range []Subtask{
		{ID: "a", ParentTaskID: "parent-1", Title: "A", Role: "builder", Status: "queued", ScopeGlobs: "[]", StepIndex: 0},
		{ID: "b", ParentTaskID: "parent-1", Title: "B", Role: "builder", Status: "queued", ScopeGlobs: "[]", StepIndex: 0},
		{ID: "c", ParentTaskID: "parent-1", Title: "C", Role: "builder", Status: "queued", ScopeGlobs: "[]", StepIndex: 1},
	} {
		if err := s.CreateSubtask(ctx, st); err != nil {
			t.Fatal(err)
		}
	}

	step0, err := s.ListSubtasksByParentAndStep(ctx, "parent-1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(step0) != 2 {
		t.Errorf("step0 len = %d, want 2", len(step0))
	}

	step1, err := s.ListSubtasksByParentAndStep(ctx, "parent-1", 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(step1) != 1 {
		t.Errorf("step1 len = %d, want 1", len(step1))
	}
	if step1[0].ID != "c" {
		t.Errorf("step1[0].ID = %q, want c", step1[0].ID)
	}
}

// TestGetMaxStepIndex returns the highest step_index for a parent.
func TestGetMaxStepIndex(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "parent-1")

	max, err := s.GetMaxStepIndex(ctx, "parent-1")
	if err != nil {
		t.Fatal(err)
	}
	if max != 0 {
		t.Errorf("empty max = %d, want 0", max)
	}

	for _, st := range []Subtask{
		{ID: "a", ParentTaskID: "parent-1", Title: "A", Role: "builder", Status: "queued", ScopeGlobs: "[]", StepIndex: 2},
		{ID: "b", ParentTaskID: "parent-1", Title: "B", Role: "builder", Status: "queued", ScopeGlobs: "[]", StepIndex: 5},
	} {
		if err := s.CreateSubtask(ctx, st); err != nil {
			t.Fatal(err)
		}
	}

	max, err = s.GetMaxStepIndex(ctx, "parent-1")
	if err != nil {
		t.Fatal(err)
	}
	if max != 5 {
		t.Errorf("max = %d, want 5", max)
	}
}

// TestSetParentActiveStep persists swarm_active_step on the task row.
func TestSetParentActiveStep(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	createTestTask(t, s, "parent-1")

	if err := s.SetParentActiveStep(ctx, "parent-1", 3); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetTask(ctx, "parent-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.SwarmActiveStep != 3 {
		t.Errorf("SwarmActiveStep = %d, want 3", got.SwarmActiveStep)
	}
}

// TestSetParentActiveStepNotFound returns ErrNotFound for missing task.
func TestSetParentActiveStepNotFound(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	if err := s.SetParentActiveStep(context.Background(), "nope", 1); err != ErrNotFound {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

// TestInsertAndGetPendingPlan covers the basic write/read round-trip on
// swarm_pending_plans.
func TestInsertAndGetPendingPlan(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	if err := s.InsertPendingPlan(ctx, "parent-pp-1", "/tmp/plan.yaml", "/tmp/reply.sock"); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetPendingPlan(ctx, "parent-pp-1")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("GetPendingPlan returned nil after insert")
	}
	if got.ParentTaskID != "parent-pp-1" {
		t.Errorf("ParentTaskID = %q", got.ParentTaskID)
	}
	if got.PlanPath != "/tmp/plan.yaml" {
		t.Errorf("PlanPath = %q", got.PlanPath)
	}
	if got.ReplySocket != "/tmp/reply.sock" {
		t.Errorf("ReplySocket = %q", got.ReplySocket)
	}
	if got.CreatedAt == "" {
		t.Errorf("CreatedAt should be populated")
	}
}

// TestInsertPendingPlanUpserts verifies the ON CONFLICT(parent_task_id) DO UPDATE
// clause: a second insert for the same parent overwrites plan_path/reply_socket.
func TestInsertPendingPlanUpserts(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	if err := s.InsertPendingPlan(ctx, "parent-pp-2", "/tmp/old.yaml", "/tmp/old.sock"); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertPendingPlan(ctx, "parent-pp-2", "/tmp/new.yaml", "/tmp/new.sock"); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetPendingPlan(ctx, "parent-pp-2")
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("expected upserted row")
	}
	if got.PlanPath != "/tmp/new.yaml" {
		t.Errorf("PlanPath after upsert = %q, want /tmp/new.yaml", got.PlanPath)
	}
	if got.ReplySocket != "/tmp/new.sock" {
		t.Errorf("ReplySocket after upsert = %q, want /tmp/new.sock", got.ReplySocket)
	}
}

// TestListAllPendingPlans returns every pending plan.
func TestListAllPendingPlans(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	if err := s.InsertPendingPlan(ctx, "parent-pp-A", "/tmp/a.yaml", "/tmp/a.sock"); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertPendingPlan(ctx, "parent-pp-B", "/tmp/b.yaml", "/tmp/b.sock"); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListAllPendingPlans(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("len(got) = %d, want 2", len(got))
	}
	parents := map[string]bool{}
	for _, e := range got {
		parents[e.ParentTaskID] = true
	}
	if !parents["parent-pp-A"] || !parents["parent-pp-B"] {
		t.Errorf("missing expected parents: %v", parents)
	}
}

// TestDeletePendingPlan removes the row and subsequent Get returns nil.
func TestDeletePendingPlan(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	if err := s.InsertPendingPlan(ctx, "parent-pp-D", "/tmp/plan.yaml", "/tmp/reply.sock"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeletePendingPlan(ctx, "parent-pp-D"); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetPendingPlan(ctx, "parent-pp-D")
	if err != nil {
		t.Fatalf("GetPendingPlan after delete returned error: %v", err)
	}
	if got != nil {
		t.Errorf("expected nil entry after delete, got %+v", got)
	}
}

// TestGetPendingPlanMissing returns nil, nil — not an error — for unknown IDs.
func TestGetPendingPlanMissing(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	got, err := s.GetPendingPlan(context.Background(), "no-such-parent")
	if err != nil {
		t.Errorf("unexpected error for missing pending plan: %v", err)
	}
	if got != nil {
		t.Errorf("expected nil for missing pending plan, got %+v", got)
	}
}
