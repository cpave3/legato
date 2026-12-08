package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

// The operator's index from before roots were kept apart (LEG-926) belongs
// to the root it was indexed under: the same rows, the same change keys, so
// nothing is indexed again. Not parallel: NewBefore swaps the migrations
// every store opens with.
func TestTheRootsMigrationKeysTheOperatorsRowsToTheirRootAndKeepsThem(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legato.db")
	old, err := NewBefore(path, "_knowledge_roots.sql")
	if err != nil {
		t.Fatal(err)
	}
	page := knowledgePageFixture("sha256:a", "1:2:3:4")
	if err := old.UpsertKnowledgePage(ctx, page, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := old.RecordKnowledgeScan(ctx, page.Root, page.IndexedAt); err != nil {
		t.Fatal(err)
	}
	before, err := old.KnowledgePageByKey(ctx, page.Root, page.PathKey)
	if err != nil {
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
	after, err := s.KnowledgePageByKey(ctx, page.Root, page.PathKey)
	if err != nil {
		t.Fatal(err)
	}
	if after.ID != before.ID || after.ChangeKey != "1:2:3:4" || after.Version != "sha256:a" || after.FirstSeenAt != before.FirstSeenAt || after.ChangedAt != before.ChangedAt {
		t.Fatalf("before %+v, after %+v", before, after)
	}
	root, err := s.KnowledgeRootByPath(ctx, page.Root)
	if err != nil || root.Kind != KnowledgeRootOperator {
		t.Fatalf("root %+v, %v", root, err)
	}
	hits, err := s.SearchKnowledge(ctx, KnowledgeSearch{Root: page.Root, Match: `"roast"*`, Limit: 10})
	if err != nil || len(hits) != 1 || hits[0].Path != page.Path {
		t.Fatalf("hits %+v, %v", hits, err)
	}
}

func TestDroppingOtherOperatorRootsKeepsTrialRoots(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	upsert := func(root string) {
		t.Helper()
		page := knowledgePageFixture("sha256:a", "1:2:3:4")
		page.Root = root
		if err := s.UpsertKnowledgePage(ctx, page, nil, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := s.RecordKnowledgeScan(ctx, root, page.IndexedAt); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddKnowledgeRoot(ctx, KnowledgeRoot{Root: "/data/eval-knowledge/et-1", Kind: KnowledgeRootTrial, Trial: "et-1"}); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{"/vault/old", "/vault/now", "/data/eval-knowledge/et-1"} {
		upsert(root)
	}

	if err := s.DropOtherOperatorRoots(ctx, "/vault/now"); err != nil {
		t.Fatal(err)
	}
	count := func(root string) int {
		keys, err := s.KnowledgePageKeys(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		return len(keys)
	}
	if count("/vault/old") != 0 || count("/vault/now") != 1 || count("/data/eval-knowledge/et-1") != 1 {
		t.Fatalf("old %d, now %d, trial %d", count("/vault/old"), count("/vault/now"), count("/data/eval-knowledge/et-1"))
	}
	if rec, _ := s.KnowledgeScanByRoot(ctx, "/data/eval-knowledge/et-1"); rec.LastScanAt == nil {
		t.Fatal("the trial root's scan record was dropped")
	}
	if rec, _ := s.KnowledgeScanByRoot(ctx, "/vault/old"); rec.LastScanAt != nil {
		t.Fatal("the old root's scan record stayed")
	}
	if root, err := s.KnowledgeRootByPath(ctx, "/vault/now"); err != nil || root.Kind != KnowledgeRootOperator {
		t.Fatalf("the current root is not recorded as the operator's: %+v, %v", root, err)
	}

	// Removing the trial root drops its rows and its record, and only those.
	if err := s.RemoveKnowledgeRoot(ctx, "/data/eval-knowledge/et-1"); err != nil {
		t.Fatal(err)
	}
	if count("/data/eval-knowledge/et-1") != 0 || count("/vault/now") != 1 {
		t.Fatal("removing the trial root dropped the wrong rows")
	}
	if _, err := s.KnowledgeRootByPath(ctx, "/data/eval-knowledge/et-1"); !errors.Is(err, ErrKnowledgeRootNotFound) {
		t.Fatalf("the trial root is still recorded: %v", err)
	}
}
