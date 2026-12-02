package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

type stubAgentChanges struct{}

func (stubAgentChanges) Changes(_ context.Context, taskID string, from service.ChangesFrom) (*service.AgentChanges, error) {
	if from == "HEAD" {
		return nil, service.ErrBadChangesFrom
	}
	return &service.AgentChanges{TaskID: taskID, From: from, Branch: "feat/login", Commits: []service.ChangesCommit{}}, nil
}

func TestAgentChangesAPI(t *testing.T) {
	t.Parallel()
	srv := NewWithSwarm(nil, nil, nil, "", nil, nil, "")
	if got := agentUIRequest(srv, http.MethodGet, "/api/agents/task1/changes"); got.Code != http.StatusServiceUnavailable {
		t.Errorf("without the service: %d", got.Code)
	}
	srv.SetAgentChangesService(stubAgentChanges{})
	answer := agentUIRequest(srv, http.MethodGet, "/api/agents/task1/changes?from=start")
	var got service.AgentChanges
	if answer.Code != http.StatusOK || json.Unmarshal(answer.Body.Bytes(), &got) != nil || got.TaskID != "task1" || got.From != service.ChangesFromStart {
		t.Errorf("%d %s", answer.Code, answer.Body.String())
	}
	if answer := agentUIRequest(srv, http.MethodGet, "/api/agents/task1/changes?from=HEAD"); answer.Code != http.StatusBadRequest {
		t.Errorf("a bad from: %d", answer.Code)
	}
	if answer := agentUIRequest(srv, http.MethodPost, "/api/agents/task1/changes"); answer.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", answer.Code)
	}
}
