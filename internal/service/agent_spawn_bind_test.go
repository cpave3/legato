package service

import (
	"context"
	"errors"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// BindSession (LEG-1134): whoever starts a replacement agent for work an
// earlier agent was on points what waits on it at the new session before
// the agent can start work. The hook runs once the session is recorded and
// before the launch command is typed; an erroring hook stops the spawn with
// no launch, so nothing starts work unbound.

func TestBindSessionRunsBeforeTheLaunchCommandIsTyped(t *testing.T) {
	t.Setenv("SHELL", "/usr/bin/zsh")
	s := newLaunchTestStore(t)
	mt := newMockTmux()
	svc := NewAgentService(s, mt, t.TempDir(), AgentServiceOptions{Adapter: &fakeAdapter{
		name:     "fake",
		launchFn: func(map[string]string, string, string, string) string { return "fake-tool --go" },
	}})
	createTask(t, s, "bind-1")

	var bound []int
	err := svc.SpawnAgent(context.Background(), "bind-1", 0, 0, AgentSpawnOptions{
		BindSession: func(session store.AgentSession) error {
			if launches := mt.paneLaunchesFor("legato-bind-1"); len(launches) != 0 {
				t.Errorf("BindSession ran after the launch: %q", launches)
			}
			if session.TaskID != "bind-1" || session.ExecutionID == "" {
				t.Errorf("session = %+v", session)
			}
			bound = append(bound, session.ID)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(bound) != 1 {
		t.Fatalf("BindSession ran %d times", len(bound))
	}
	if launches := mt.paneLaunchesFor("legato-bind-1"); len(launches) != 1 {
		t.Fatalf("pane launches = %q, want one after the bind", launches)
	}
}

// A bind that cannot point the waiter at the session fails the spawn: no
// launch is typed, the session is gone, and the execution is failed — the
// waiter is left as it was, with nothing started.
func TestAnErroringBindSessionFailsTheSpawnBeforeAnyLaunch(t *testing.T) {
	t.Setenv("SHELL", "/usr/bin/zsh")
	s := newLaunchTestStore(t)
	mt := newMockTmux()
	svc := NewAgentService(s, mt, t.TempDir(), AgentServiceOptions{Adapter: &fakeAdapter{
		name:     "fake",
		launchFn: func(map[string]string, string, string, string) string { return "fake-tool --go" },
	}})
	createTask(t, s, "bind-2")

	bindErr := errors.New("the step cannot take the session")
	err := svc.SpawnAgent(context.Background(), "bind-2", 0, 0, AgentSpawnOptions{
		BindSession: func(store.AgentSession) error { return bindErr },
	})
	if !errors.Is(err, bindErr) {
		t.Fatalf("SpawnAgent = %v, want the bind's error", err)
	}
	if launches := mt.paneLaunchesFor("legato-bind-2"); len(launches) != 0 {
		t.Fatalf("the launch was typed: %q", launches)
	}
	if mt.sessionAlive("legato-bind-2") {
		t.Fatal("the session of a failed bind was left running")
	}
	if sessions, err := svc.ListAgents(context.Background()); err != nil {
		t.Fatal(err)
	} else {
		for _, a := range sessions {
			if a.TaskID == "bind-2" && a.Status == "running" {
				t.Fatalf("a failed bind left a running agent: %+v", a)
			}
		}
	}
}

// Without a hook nothing changes: the launch happens as before.
func TestSpawnAgentWithoutBindSessionLaunchesAsBefore(t *testing.T) {
	t.Setenv("SHELL", "/usr/bin/zsh")
	s := newLaunchTestStore(t)
	mt := newMockTmux()
	svc := NewAgentService(s, mt, t.TempDir(), AgentServiceOptions{Adapter: &fakeAdapter{
		name:     "fake",
		launchFn: func(map[string]string, string, string, string) string { return "fake-tool --go" },
	}})
	createTask(t, s, "bind-3")
	if err := svc.SpawnAgent(context.Background(), "bind-3", 0, 0); err != nil {
		t.Fatal(err)
	}
	if launches := mt.paneLaunchesFor("legato-bind-3"); len(launches) != 1 {
		t.Fatalf("pane launches = %q", launches)
	}
}
