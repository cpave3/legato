package store

import (
	"context"
	"testing"
	"time"
)

func TestKnowledgeSyncIsEmptyUntilWritten(t *testing.T) {
	t.Parallel()
	rec, err := newTestStore(t).KnowledgeSync(context.Background())
	if err != nil || rec.State != "" || rec.PID != 0 || rec.Since != nil || rec.RetryRequestedAt != nil {
		t.Fatalf("rec = %+v, %v", rec, err)
	}
}

func TestKnowledgeSyncIsWrittenAndReadBack(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 7, 4, 0, 0, 123_000_000, time.UTC)
	later := at.Add(30 * time.Second)
	want := KnowledgeSyncRecord{State: "synced", Detail: "", Since: &at, PID: 4242, AuthFailingSince: &at, LastSyncedAt: &later}
	if err := s.PutKnowledgeSync(ctx, want, nil); err != nil {
		t.Fatal(err)
	}
	got, err := s.KnowledgeSync(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "synced" || got.PID != 4242 || !got.Since.Equal(at) || !got.AuthFailingSince.Equal(at) || !got.LastSyncedAt.Equal(later) {
		t.Fatalf("got %+v", got)
	}
	if err := s.PutKnowledgeSync(ctx, KnowledgeSyncRecord{State: "stopped", Detail: "Legato stopped", Since: &later}, nil); err != nil {
		t.Fatal(err)
	}
	got, _ = s.KnowledgeSync(ctx)
	if got.State != "stopped" || got.Detail != "Legato stopped" || got.PID != 0 || got.AuthFailingSince != nil || got.LastSyncedAt != nil {
		t.Fatalf("got %+v", got)
	}
}

// A retry asked for after the holder read the row survives its write; the
// one it read is cleared in the write that acts on it.
func TestARetryRequestIsClearedOnlyByTheWriteThatConsumedIt(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	first := time.Date(2026, 12, 7, 4, 0, 0, 0, time.UTC)
	second := first.Add(time.Second)
	if err := s.RequestKnowledgeSyncRetry(ctx, first); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.KnowledgeSync(ctx); got.RetryRequestedAt == nil || !got.RetryRequestedAt.Equal(first) {
		t.Fatalf("retry = %v", got.RetryRequestedAt)
	}
	if err := s.PutKnowledgeSync(ctx, KnowledgeSyncRecord{State: "running"}, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.KnowledgeSync(ctx); got.RetryRequestedAt == nil {
		t.Fatal("a write that consumed nothing cleared the retry")
	}
	if err := s.RequestKnowledgeSyncRetry(ctx, second); err != nil {
		t.Fatal(err)
	}
	if err := s.PutKnowledgeSync(ctx, KnowledgeSyncRecord{State: "running"}, &first); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.KnowledgeSync(ctx); got.RetryRequestedAt == nil || !got.RetryRequestedAt.Equal(second) {
		t.Fatalf("a newer retry was lost: %v", got.RetryRequestedAt)
	}
	if err := s.PutKnowledgeSync(ctx, KnowledgeSyncRecord{State: "running"}, &second); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.KnowledgeSync(ctx); got.RetryRequestedAt != nil || got.State != "running" {
		t.Fatalf("got %+v", got)
	}
}

// The duplicate (LEG-849) is kept as JSON {kind, path, detected_at} and
// written with the rest of the row: a write without one clears it.
func TestKnowledgeSyncKeepsTheDuplicateAsJSON(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 7, 4, 0, 0, 0, time.UTC)
	dup := &KnowledgeSyncDuplicate{Kind: "flatpak", Path: "/home/x/vault", DetectedAt: at}
	if err := s.PutKnowledgeSync(ctx, KnowledgeSyncRecord{State: "another_sync", Since: &at, Duplicate: dup}, nil); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := s.db.GetContext(ctx, &raw, `SELECT duplicate FROM knowledge_sync WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if raw != `{"kind":"flatpak","path":"/home/x/vault","detected_at":"2026-12-07T04:00:00Z"}` {
		t.Fatalf("duplicate = %s", raw)
	}
	got, err := s.KnowledgeSync(ctx)
	if err != nil || got.Duplicate == nil || *got.Duplicate != *dup {
		t.Fatalf("got %+v, %v", got.Duplicate, err)
	}
	if err := s.PutKnowledgeSync(ctx, KnowledgeSyncRecord{State: "running", Since: &at}, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.KnowledgeSync(ctx); got.Duplicate != nil {
		t.Fatalf("duplicate kept: %+v", got.Duplicate)
	}
}
