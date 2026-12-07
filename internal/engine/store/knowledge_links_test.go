package store

import (
	"context"
	"path/filepath"
	"testing"
)

// Pages indexed before links were (LEG-839) have no link rows: the
// backfill forgets every page's change key, so the next scan indexes each
// again, links and all. Not parallel: NewBefore swaps the migrations every
// store opens with.
func TestTheLinksBackfillMakesTheNextScanIndexEveryPageAgain(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legato.db")
	old, err := NewBefore(path, "_knowledge_links_backfill.sql")
	if err != nil {
		t.Fatal(err)
	}
	if err := old.UpsertKnowledgePage(ctx, knowledgePageFixture("sha256:a", "1:2:3:4"), nil, nil); err != nil {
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
	keys, err := s.KnowledgePageKeys(ctx, "/vault/pages")
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 1 || keys[0].ChangeKey != "" {
		t.Fatalf("keys = %+v", keys)
	}
}
