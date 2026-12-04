package service

import (
	"context"
	"errors"
	"testing"
)

type failingSessionEnv struct{}

func (failingSessionEnv) SessionEnv(context.Context, string, string) (map[string]string, error) {
	return nil, errors.New("the placeholder could not be written")
}

// A session whose credential environment cannot be made is not started:
// that environment is also what hides the host's secrets from the agent
// (HiddenEnv), so starting without it would hand them over.
func TestASpawnWhoseCredentialEnvironmentFailsIsRefused(t *testing.T) {
	t.Parallel()
	svc, s, mt := newTestAgentService(t)
	svc.(interface{ SetSessionEnv(SessionEnvProvider) }).SetSessionEnv(failingSessionEnv{})
	createTask(t, s, "task-1")
	err := svc.SpawnAgent(context.Background(), "task-1", 0, 0, AgentSpawnOptions{})
	if err == nil {
		t.Fatal("the agent started without its credential environment")
	}
	if mt.sessions["legato-task-1"] {
		t.Fatal("a tmux session was left")
	}
}
