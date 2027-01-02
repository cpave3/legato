package main

import (
	"context"
	"encoding/json"
	"testing"
)

func TestAgentStartUsesTaskRoute(t *testing.T) {
	called := false
	err := startTaskAgent(t.Context(), func(_ context.Context, method, path string, body []byte) (int, string, error) {
		called = true
		var got map[string]string
		if json.Unmarshal(body, &got) != nil || method != "POST" || path != "/api/tasks/task-1/agent" || got["agent_kind"] != "quaver" || got["session_policy"] != "resume" || got["model"] != "local/coder" {
			t.Fatalf("%s %s %s", method, path, body)
		}
		return 202, "", nil
	}, "task-1", "quaver", "local/coder", "resume")
	if !called || err != nil {
		t.Fatal(err)
	}
}
