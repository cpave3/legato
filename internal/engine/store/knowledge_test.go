package store

import (
	"context"
	"testing"
	"time"
)

func knowledgePageFixture(version, changeKey string) KnowledgePage {
	return KnowledgePage{
		Root: "/vault/pages", Path: "general/Café.md", PathKey: "general/café.md", BaseKey: "café",
		Title: "Café", ChangeKey: changeKey, Version: version, Aliases: []string{},
		Tags:      []KnowledgeTag{{Key: "coffee", Display: "Coffee"}},
		Headings:  []string{"Beans"},
		Body:      "Roasting notes\n",
		IndexedAt: time.Date(2026, 12, 5, 14, 3, 0, 0, time.UTC),
	}
}

func TestAKnowledgePageIsWrittenWithItsTagsSearchRowAndWrite(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	page := knowledgePageFixture("sha256:a", "1:2:3:4")
	write := &KnowledgeWrite{Kind: "create", HashAfter: "sha256:a", TaskID: "T1", WrittenAt: page.IndexedAt}
	if err := s.UpsertKnowledgePage(ctx, page, write, nil); err != nil {
		t.Fatal(err)
	}
	got, err := s.KnowledgePageByKey(ctx, "/vault/pages", "general/café.md")
	if err != nil {
		t.Fatal(err)
	}
	if got.Path != "general/Café.md" || got.Version != "sha256:a" || len(got.Tags) != 1 || got.Tags[0].Display != "Coffee" {
		t.Fatalf("page = %+v", got)
	}
	if got.FirstSeenAt != "2026-12-05T14:03:00Z" {
		t.Fatalf("first seen %q", got.FirstSeenAt)
	}
	var hits int
	if err := s.db.GetContext(ctx, &hits, `SELECT COUNT(*) FROM knowledge_fts WHERE knowledge_fts MATCH 'roast' AND rowid = ?`, got.ID); err != nil || hits != 1 {
		t.Fatalf("search hits %d, %v", hits, err)
	}
	var writes int
	if err := s.db.GetContext(ctx, &writes, `SELECT COUNT(*) FROM knowledge_writes WHERE root = ? AND path = ? AND task_id = 'T1'`, page.Root, page.Path); err != nil || writes != 1 {
		t.Fatalf("writes %d, %v", writes, err)
	}
}

func TestAKnowledgePageWrittenAgainKeepsItsIDAndFirstSeen(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	first := knowledgePageFixture("sha256:a", "1:2:3:4")
	if err := s.UpsertKnowledgePage(ctx, first, nil, nil); err != nil {
		t.Fatal(err)
	}
	before, _ := s.KnowledgePageByKey(ctx, first.Root, first.PathKey)
	second := knowledgePageFixture("sha256:b", "9:9:9:9")
	second.Tags = nil
	second.Body = "Grinding\n"
	second.IndexedAt = first.IndexedAt.Add(time.Hour)
	if err := s.UpsertKnowledgePage(ctx, second, nil, nil); err != nil {
		t.Fatal(err)
	}
	after, err := s.KnowledgePageByKey(ctx, first.Root, first.PathKey)
	if err != nil {
		t.Fatal(err)
	}
	if after.ID != before.ID || after.FirstSeenAt != before.FirstSeenAt || after.Version != "sha256:b" || len(after.Tags) != 0 {
		t.Fatalf("before %+v, after %+v", before, after)
	}
	var stale int
	_ = s.db.GetContext(ctx, &stale, `SELECT COUNT(*) FROM knowledge_fts WHERE knowledge_fts MATCH 'roast'`)
	if stale != 0 {
		t.Fatal("the old search row is still there")
	}
}

func TestAConditionalKnowledgeUpsertWritesOnlyOverTheKeyItKnew(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx := context.Background()
	page := knowledgePageFixture("sha256:a", "1:2:3:4")
	if wrote, err := s.UpsertKnowledgePageIf(ctx, page, "", nil); err != nil || !wrote {
		t.Fatalf("first: wrote %v, %v", wrote, err)
	}
	// A second "no row yet" loses: the row exists now.
	if wrote, err := s.UpsertKnowledgePageIf(ctx, page, "", nil); err != nil || wrote {
		t.Fatalf("again with no key: wrote %v, %v", wrote, err)
	}
	next := knowledgePageFixture("sha256:b", "5:6:7:8")
	if wrote, err := s.UpsertKnowledgePageIf(ctx, next, "0:0:0:0", nil); err != nil || wrote {
		t.Fatalf("stale key: wrote %v, %v", wrote, err)
	}
	if wrote, err := s.UpsertKnowledgePageIf(ctx, next, "1:2:3:4", nil); err != nil || !wrote {
		t.Fatalf("current key: wrote %v, %v", wrote, err)
	}
	got, _ := s.KnowledgePageByKey(ctx, page.Root, page.PathKey)
	if got.ChangeKey != "5:6:7:8" {
		t.Fatalf("change key %q", got.ChangeKey)
	}
}

func TestAMissingKnowledgePageIsErrNotFound(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	if _, err := s.KnowledgePageByKey(context.Background(), "/vault", "nope.md"); err != ErrKnowledgePageNotFound {
		t.Fatalf("err = %v", err)
	}
}
