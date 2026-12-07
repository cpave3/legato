package store

import (
	"context"
	"path/filepath"
	"testing"
)

// Making the two tables again for Antigravity keeps every resume record,
// conversation and run (the runs would go with their conversations if they
// were not moved aside). Not parallel: NewBefore swaps the migrations every
// store opens with.
func TestTheAntigravityKindMigrationKeepsEveryRow(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legato.db")
	old, err := NewBefore(path, "_antigravity_agent_kind.sql")
	if err != nil {
		t.Fatal(err)
	}
	createTestTask(t, old, "task-1")
	id := nativeSessionOwner(t, old, "task-1", "codex", "exec-1", nil)
	if _, err := old.RecordTaskNativeSession(ctx, "task-1", id, "exec-1", "codex", "thread-1", "/repo", "/codex"); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	record, err := s.GetTaskNativeSession(ctx, "task-1", "codex")
	if err != nil || record == nil || record.ProviderSessionID != "thread-1" {
		t.Fatalf("resume record = %+v, %v", record, err)
	}
	var conversations, runs int
	if err := s.db.Get(&conversations, `SELECT COUNT(*) FROM agent_conversations WHERE provider_session_id = 'thread-1'`); err != nil || conversations != 1 {
		t.Fatalf("conversations = %d, %v", conversations, err)
	}
	if err := s.db.Get(&runs, `SELECT COUNT(*) FROM agent_conversation_runs WHERE execution_id = 'exec-1'`); err != nil || runs != 1 {
		t.Fatalf("runs = %d, %v", runs, err)
	}
	// An Antigravity conversation is now recorded too.
	createTestTask(t, s, "task-2")
	next := nativeSessionOwner(t, s, "task-2", "antigravity", "exec-2", nil)
	if _, err := s.RecordTaskNativeSession(ctx, "task-2", next, "exec-2", "antigravity", "agy-1", "/repo", "/home/me/.gemini/antigravity-cli"); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Get(&conversations, `SELECT COUNT(*) FROM agent_conversations WHERE agent_kind = 'antigravity'`); err != nil || conversations != 1 {
		t.Fatalf("antigravity conversations = %d, %v", conversations, err)
	}
}
