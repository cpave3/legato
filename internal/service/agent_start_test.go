package service

import (
	"context"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// startedBy is what the agent list says started the agent of a task.
func startedBy(t *testing.T, svc AgentService, taskID string) StartKind {
	t.Helper()
	agents, err := svc.ListAgents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, agent := range agents {
		if agent.TaskID == taskID {
			return agent.StartKind
		}
	}
	t.Fatalf("no agent %s in %+v", taskID, agents)
	return ""
}

func TestTheAgentListSaysWhatStartedAnAgent(t *testing.T) {
	t.Parallel()
	svc, db, _ := newTestAgentService(t)
	ctx := context.Background()
	for _, tc := range []struct {
		task string
		opts []AgentSpawnOptions
		want StartKind
	}{
		{"board", []AgentSpawnOptions{{Start: StartBoard}}, "board"},
		{"review", []AgentSpawnOptions{{Start: StartReview}}, "review"},
		// Never refused: a caller that names no kind, or one Legato does
		// not know, still starts its agent.
		{"none", nil, "unknown"},
		{"blank", []AgentSpawnOptions{{}}, "unknown"},
		{"made-up", []AgentSpawnOptions{{Start: "made-up"}}, "unknown"},
	} {
		if err := db.CreateTask(ctx, store.Task{ID: tc.task, Title: tc.task, Status: "Doing"}); err != nil {
			t.Fatal(err)
		}
		if err := svc.SpawnAgent(ctx, tc.task, 80, 24, tc.opts...); err != nil {
			t.Fatalf("starting %s: %v", tc.task, err)
		}
		if got := startedBy(t, svc, tc.task); got != tc.want {
			t.Errorf("%s was started by %q, want %q", tc.task, got, tc.want)
		}
	}
}

// An agent brought back is counted by how, not again by what first started
// it.
func TestAnAgentBroughtBackIsStartedByWhatBroughtItBack(t *testing.T) {
	f := newRestartFixture(t)
	ctx := context.Background()
	createTask(t, f.store, "task-r")
	cwd := t.TempDir()
	if err := f.svc.SpawnAgent(ctx, "task-r", 0, 0, AgentSpawnOptions{Start: StartBoard, AgentKind: "claude-code", WorkingDir: cwd}); err != nil {
		t.Fatal(err)
	}
	f.reportConversation(t, "task-r", cwd)
	if err := f.svc.(AgentRestarter).RestartAgent(ctx, "task-r", nil); err != nil {
		t.Fatal(err)
	}
	if got := startedBy(t, f.svc, "task-r"); got != StartRestart {
		t.Errorf("a reloaded agent was started by %q, want %q", got, StartRestart)
	}

	f.reportConversation(t, "task-r", cwd)
	f.crash()
	if _, err := f.interrupted().SweepInterruptedAgents(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.interrupted().ResumeInterruptedAgent(ctx, "task-r", false); err != nil {
		t.Fatal(err)
	}
	if got := startedBy(t, f.svc, "task-r"); got != StartInterrupted {
		t.Errorf("a resumed interrupted agent was started by %q, want %q", got, StartInterrupted)
	}
}
