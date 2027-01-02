package store

import (
	"context"
	"path/filepath"
	"testing"
)

// Making the two tables again for Pi keeps every resume record, conversation
// and run. Not parallel: NewBefore swaps the migrations every store opens with.
func TestThePiKindMigrationKeepsEveryRow(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legato.db")
	old, err := NewBefore(path, "_pi_agent_kind.sql")
	if err != nil {
		t.Fatal(err)
	}
	createTestTask(t, old, "task-1")
	id := nativeSessionOwner(t, old, "task-1", "antigravity", "exec-1", nil)
	if _, err := old.RecordTaskNativeSession(ctx, "task-1", id, "exec-1", "antigravity", "agy-1", "/repo", "/home/me/.gemini/antigravity-cli"); err != nil {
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
	record, err := s.GetTaskNativeSession(ctx, "task-1", "antigravity")
	if err != nil || record == nil || record.ProviderSessionID != "agy-1" {
		t.Fatalf("resume record = %+v, %v", record, err)
	}
	var conversations, runs int
	if err := s.db.Get(&conversations, `SELECT COUNT(*) FROM agent_conversations WHERE provider_session_id = 'agy-1'`); err != nil || conversations != 1 {
		t.Fatalf("conversations = %d, %v", conversations, err)
	}
	if err := s.db.Get(&runs, `SELECT COUNT(*) FROM agent_conversation_runs WHERE execution_id = 'exec-1'`); err != nil || runs != 1 {
		t.Fatalf("runs = %d, %v", runs, err)
	}

	createTestTask(t, s, "task-2")
	next := nativeSessionOwner(t, s, "task-2", "pi", "exec-2", nil)
	if _, err := s.RecordTaskNativeSession(ctx, "task-2", next, "exec-2", "pi", "pi-sess-1", "/repo", "/home/me/.pi/agent"); err != nil {
		t.Fatal(err)
	}
	if err := s.db.Get(&conversations, `SELECT COUNT(*) FROM agent_conversations WHERE agent_kind = 'pi'`); err != nil || conversations != 1 {
		t.Fatalf("pi conversations = %d, %v", conversations, err)
	}
}

func TestQuaverResumeKeepsPiIdentitySeparate(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legato.db")
	old, err := NewBefore(path, "_quaver_agent_kind.sql")
	if err != nil {
		t.Fatal(err)
	}
	createTestTask(t, old, "work")
	id := nativeSessionOwner(t, old, "work", "pi", "pi-exec", nil)
	if _, err := old.RecordTaskNativeSession(ctx, "work", id, "pi-exec", "pi", "stock", "/repo", "/pi"); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	next := nativeSessionOwner(t, s, "work", "quaver", "quaver-exec", nil)
	if _, err := s.RecordTaskNativeSession(ctx, "work", next, "quaver-exec", "quaver", "local", "/repo", "/pi"); err != nil {
		t.Fatal(err)
	}
	for kind, want := range map[string]string{"pi": "stock", "quaver": "local"} {
		got, err := s.GetTaskNativeSession(ctx, "work", kind)
		if err != nil || got == nil || got.ProviderSessionID != want {
			t.Fatalf("%s: %+v %v", kind, got, err)
		}
	}
}
