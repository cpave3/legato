package service

import (
	"context"
	"testing"
)

// A task that is not there has no project; a task that cannot be read is an
// error, not "no project".
func TestSpawnProjectKeyTellsAMissingTaskFromAnUnreadableOne(t *testing.T) {
	t.Parallel()
	svc, s, _ := newTestAgentService(t)
	a := svc.(*agentService)
	ctx := context.Background()
	if key, err := a.spawnProjectKey(ctx, "no-such-task", t.TempDir(), ""); err != nil || key != "" {
		t.Fatalf("missing task: %q, %v", key, err)
	}
	if _, err := s.DB().ExecContext(ctx, `ALTER TABLE tasks RENAME TO tasks_away`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.spawnProjectKey(ctx, "task-1", t.TempDir(), ""); err == nil {
		t.Fatal("an unreadable task gave no error")
	}
}
