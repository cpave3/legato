package store

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func TestAKnowledgePageIsDeletedOnlyWhileItsKeyIsTheOneRead(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	page := knowledgePageFixture("sha256:a", "1:2:3:4")
	if err := s.UpsertKnowledgePage(ctx, page, &KnowledgeWrite{Kind: "create", HashAfter: "sha256:a"}, nil); err != nil {
		t.Fatal(err)
	}
	row, _ := s.KnowledgePageByKey(ctx, page.Root, page.PathKey)
	if deleted, err := s.DeleteKnowledgePageIf(ctx, row.ID, "0:0:0:0", nil); err != nil || deleted {
		t.Fatalf("stale key: deleted %v, %v", deleted, err)
	}
	if deleted, err := s.DeleteKnowledgePageIf(ctx, row.ID, "1:2:3:4", nil); err != nil || !deleted {
		t.Fatalf("current key: deleted %v, %v", deleted, err)
	}
	if _, err := s.KnowledgePageByKey(ctx, page.Root, page.PathKey); err != ErrKnowledgePageNotFound {
		t.Fatalf("row still there: %v", err)
	}
	for table, query := range map[string]string{
		"tags":   `SELECT COUNT(*) FROM knowledge_tags`,
		"search": `SELECT COUNT(*) FROM knowledge_fts`,
	} {
		var n int
		if err := s.db.GetContext(ctx, &n, query); err != nil || n != 0 {
			t.Fatalf("%s rows %d, %v", table, n, err)
		}
	}
	var writes int
	if err := s.db.GetContext(ctx, &writes, `SELECT COUNT(*) FROM knowledge_writes`); err != nil || writes != 1 {
		t.Fatalf("write records %d, %v", writes, err)
	}
}

func TestPagesAndScanRecordsOfOtherRootsAreDeletedButWritesKept(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	old := knowledgePageFixture("sha256:a", "1:2:3:4")
	old.Root = "/vault/old"
	current := knowledgePageFixture("sha256:b", "5:6:7:8")
	current.Root = "/vault/new"
	for _, p := range []KnowledgePage{old, current} {
		if err := s.UpsertKnowledgePage(ctx, p, &KnowledgeWrite{Kind: "create", HashAfter: p.Version}, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := s.RecordKnowledgeScan(ctx, p.Root, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.DeleteKnowledgePagesOutsideRoot(ctx, "/vault/new"); err != nil {
		t.Fatal(err)
	}
	keys, err := s.KnowledgePageKeys(ctx, "/vault/old")
	if err != nil || len(keys) != 0 {
		t.Fatalf("old root keeps %v, %v", keys, err)
	}
	keys, err = s.KnowledgePageKeys(ctx, "/vault/new")
	if err != nil || len(keys) != 1 || keys[0].Path != current.Path || keys[0].ChangeKey != "5:6:7:8" {
		t.Fatalf("new root keys %+v, %v", keys, err)
	}
	var search int
	_ = s.db.GetContext(ctx, &search, `SELECT COUNT(*) FROM knowledge_fts`)
	if search != 1 {
		t.Fatalf("search rows %d", search)
	}
	if rec, err := s.KnowledgeScanByRoot(ctx, "/vault/old"); err != nil || rec.LastScanAt != nil {
		t.Fatalf("old root's scan record %+v, %v", rec, err)
	}
	var writes int
	_ = s.db.GetContext(ctx, &writes, `SELECT COUNT(*) FROM knowledge_writes`)
	if writes != 2 {
		t.Fatalf("write records %d", writes)
	}
}

func TestAScanRecordCountsPagesAndConflictedCopiesAndClearsUnavailable(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 5, 14, 3, 0, 0, time.UTC)
	if err := s.MarkKnowledgeScanUnavailable(ctx, "/vault/pages", at, "the folder is missing"); err != nil {
		t.Fatal(err)
	}
	// A second failure keeps when it became unavailable.
	if err := s.MarkKnowledgeScanUnavailable(ctx, "/vault/pages", at.Add(time.Minute), "still missing"); err != nil {
		t.Fatal(err)
	}
	rec, err := s.KnowledgeScanByRoot(ctx, "/vault/pages")
	if err != nil || rec.UnavailableSince == nil || !rec.UnavailableSince.Equal(at) || rec.Error != "still missing" {
		t.Fatalf("unavailable record %+v, %v", rec, err)
	}

	page := knowledgePageFixture("sha256:a", "1:2:3:4")
	copyOf := knowledgePageFixture("sha256:b", "5:6:7:8")
	copyOf.Path, copyOf.PathKey = "general/Café (Conflicted copy laptop 202612051403).md", "general/café (conflicted copy laptop 202612051403).md"
	copyOf.ConflictOf = sql.NullString{String: "general/Café.md", Valid: true}
	for _, p := range []KnowledgePage{page, copyOf} {
		if err := s.UpsertKnowledgePage(ctx, p, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := s.KnowledgePageByKey(ctx, copyOf.Root, copyOf.PathKey)
	if got.ConflictOf.String != "general/Café.md" {
		t.Fatalf("conflict_of %+v", got.ConflictOf)
	}
	rec, err = s.RecordKnowledgeScan(ctx, "/vault/pages", at.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if rec.PageCount != 2 || rec.Conflicted != 1 || rec.UnavailableSince != nil || rec.Error != "" ||
		rec.LastScanAt == nil || !rec.LastScanAt.Equal(at.Add(2*time.Minute)) {
		t.Fatalf("record %+v", rec)
	}
	if again, _ := s.KnowledgeScanByRoot(ctx, "/vault/pages"); again.PageCount != 2 || again.LastScanAt == nil {
		t.Fatalf("read back %+v", again)
	}
}

func TestAnEmptyKeyStandsForNoKeyInAConditionalUpsert(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	// A row whose key was never known (a backfill's '') is taken over by
	// a page read with no key known.
	if err := s.UpsertKnowledgePage(ctx, knowledgePageFixture("sha256:a", ""), nil, nil); err != nil {
		t.Fatal(err)
	}
	if wrote, err := s.UpsertKnowledgePageIf(ctx, knowledgePageFixture("sha256:b", "5:6:7:8"), "", nil); err != nil || !wrote {
		t.Fatalf("wrote %v, %v", wrote, err)
	}
}
