package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

func TestATitleThatCannotBeAFileNameNeedsAName(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	for title, want := range map[string]string{
		"Why: rollback?":         "title \"Why: rollback?\" has `:`, `?`; give a name that has none",
		`Say "hi" | <b>`:         "title \"Say \"hi\" | <b>\" has `\"`, `|`, `<`, `>`; give a name that has none",
		`a/b\c*d:e/`:             "title \"a/b\\c*d:e/\" has `/`, `\\`, `*`, `:`; give a name that has none",
		"Trailing.":              `"Trailing." ends with a dot; give a name that has none`,
		" Leading":               `" Leading" starts with a space; give a name that has none`,
		".hidden":                `".hidden" starts with a dot; give a name that has none`,
		"tab\there":              `"tab\there" contains U+0009; give a name that has none`,
		strings.Repeat("é", 121): `"` + strings.Repeat("é", 121) + `" is 121 characters, over 120; give a name that has none`,
	} {
		_, err := f.svc.Create(ctx, agentActor, CreatePage{Title: title, Body: "x"})
		code := KnowledgeInvalidPath
		if strings.HasPrefix(title, "éé") {
			code = KnowledgeNameTooLong
		}
		if kerr := wantKnowledgeError(t, err, code); kerr.Message != want {
			t.Errorf("%q: %q\nwant %q", title, kerr.Message, want)
		}
	}
	entries, err := os.ReadDir(f.vault)
	if err != nil || len(entries) != 0 {
		t.Fatalf("the vault has %v (%v)", entries, err)
	}
	// A name is one segment, checked by the same rules.
	_, err = f.svc.Create(ctx, agentActor, CreatePage{Title: "x", Name: "a/b", Body: "x"})
	if kerr := wantKnowledgeError(t, err, KnowledgeInvalidPath); !strings.Contains(kerr.Message, `"/"`) {
		t.Errorf("name a/b: %q", kerr.Message)
	}
}

func TestANamedPageKeepsItsTitleAsAnAliasThatSearchFinds(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	written, err := f.svc.Create(ctx, agentActor, CreatePage{Title: "Why: rollback?", Name: "Why rollback", Body: "Because.", Tags: []string{"ops"}})
	if err != nil {
		t.Fatal(err)
	}
	if written.Path != "general/Why rollback.md" {
		t.Fatalf("path %q", written.Path)
	}
	got := mustRead(t, filepath.Join(f.vault, "general", "Why rollback.md"))
	want := "---\ncreated: 2026-12-05T14:03:00\nupdated: 2026-12-05T14:03:00\ntags:\n  - ops\naliases:\n  - 'Why: rollback?'\nlegato:\n"
	if !strings.HasPrefix(got, want) {
		t.Fatalf("file:\n%s\nwant it to start:\n%s", got, want)
	}

	if _, err := f.svc.Create(ctx, agentActor, CreatePage{Title: "Kubernetes upgrades", Name: "k8s", Body: "Drain first."}); err != nil {
		t.Fatal(err)
	}
	if got := searchPaths(t, f, SearchQuery{Query: "kubernetes"}); len(got) != 1 || got[0] != "general/k8s.md" {
		t.Fatalf("search by the alias: %v", got)
	}

	// An edit keeps the alias.
	view, err := f.svc.Read(ctx, "general/k8s")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Edit(ctx, agentActor, EditPage{Path: view.Path, Version: view.Version, Body: "Cordon, then drain."}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(mustRead(t, filepath.Join(f.vault, "general", "k8s.md")), "aliases:\n  - Kubernetes upgrades\n") {
		t.Fatal("the edit lost the alias")
	}
}

func TestANameThatIsTheTitleAddsNoAlias(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	for _, in := range []CreatePage{
		{Title: "Same", Name: "Same"},
		{Title: "Notes", Name: "Notes.md"},
		{Title: "Café", Name: "Café"}, // NFD title, NFC name
		{Name: "Untitled"},
	} {
		written, err := f.svc.Create(ctx, agentActor, in)
		if err != nil {
			t.Fatalf("%+v: %v", in, err)
		}
		if got := mustRead(t, filepath.Join(f.vault, filepath.FromSlash(written.Path))); strings.Contains(got, "aliases") {
			t.Errorf("%+v has aliases:\n%s", in, got)
		}
	}
	// A name that differs only in case does add one, in NFC.
	written, err := f.svc.Create(ctx, agentActor, CreatePage{Title: "Résumé", Name: "résumé notes"})
	if err != nil {
		t.Fatal(err)
	}
	if got := mustRead(t, filepath.Join(f.vault, filepath.FromSlash(written.Path))); !strings.Contains(got, "aliases:\n  - Résumé\n") {
		t.Fatalf("no NFC alias:\n%s", got)
	}
}

func TestATitleMatchRanksAboveAnAliasAndAnAliasAboveATag(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	indexRow(t, f, store.KnowledgePage{Path: "f/b.md", Title: "b", Tags: []store.KnowledgeTag{{Key: "zebra", Display: "zebra"}}, Body: "x"})
	indexRow(t, f, store.KnowledgePage{Path: "f/c.md", Title: "c", Aliases: []string{"zebra"}, Body: "x"})
	indexRow(t, f, store.KnowledgePage{Path: "f/a.md", Title: "zebra", Body: "x"})
	for _, name := range []string{"d", "e", "g", "h", "i"} {
		indexRow(t, f, store.KnowledgePage{Path: "f/" + name + ".md", Title: name, Body: "x"})
	}
	if got := strings.Join(searchPaths(t, f, SearchQuery{Query: "zebra"}), " "); got != "f/a.md f/c.md f/b.md" {
		t.Fatalf("order %s", got)
	}
}

func TestABodyThatStartsWithFrontmatterIsRefused(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	const message = "the body starts with frontmatter (a line --- … ---); remove the first ---, or give tags as the tags argument"
	front := "---\ntags: [ops]\n---\nText.\n"
	_, err := f.svc.Create(ctx, agentActor, CreatePage{Title: "Front", Body: front})
	if kerr := wantKnowledgeError(t, err, KnowledgeBodyHasFrontmatter); kerr.Message != message {
		t.Fatalf("message %q", kerr.Message)
	}
	if _, err := os.Stat(filepath.Join(f.vault, "general")); !os.IsNotExist(err) {
		t.Fatal("a refused create wrote something")
	}
	// A lone rule at the top is a thematic break.
	written, err := f.svc.Create(ctx, agentActor, CreatePage{Title: "Rule", Body: "---\n\nText after a rule.\n"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.Edit(ctx, agentActor, EditPage{Path: written.Path, Version: written.Version, Body: front})
	wantKnowledgeError(t, err, KnowledgeBodyHasFrontmatter)
	// Appended text is never frontmatter.
	if _, err := f.svc.Append(ctx, agentActor, AppendPage{Path: written.Path, Text: front}); err != nil {
		t.Fatal(err)
	}
	// The title rules come first.
	_, err = f.svc.Create(ctx, agentActor, CreatePage{Title: "Why?", Body: front})
	wantKnowledgeError(t, err, KnowledgeInvalidPath)
}

// writeCount is how many writes the knowledge base has recorded.
func writeCount(t *testing.T, f *knowledgeFixture) int {
	t.Helper()
	var n int
	if err := f.db.DB().Get(&n, `SELECT COUNT(*) FROM knowledge_writes`); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAPageIsAtMostOneMebibyte(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	const limit = 1 << 20
	file := filepath.Join(f.vault, "general", "Big.md")

	_, err := f.svc.Create(ctx, agentActor, CreatePage{Title: "Big", Body: strings.Repeat("a", limit)})
	kerr := wantKnowledgeError(t, err, KnowledgePageTooLarge)
	if !strings.HasPrefix(kerr.Message, "page would be ") || !strings.HasSuffix(kerr.Message, " bytes; the limit is 1048576") {
		t.Fatalf("message %q", kerr.Message)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("a refused create wrote the page")
	}

	// An edit: measure the frontmatter, then fill the page to the limit.
	written, err := f.svc.Create(ctx, agentActor, CreatePage{Title: "Big", Body: "x"})
	if err != nil {
		t.Fatal(err)
	}
	front := len(mustRead(t, file)) - len("x\n")
	exact := strings.Repeat("a", limit-front-1) + "\n"
	writes, small := writeCount(t, f), mustRead(t, file)
	_, err = f.svc.Edit(ctx, agentActor, EditPage{Path: written.Path, Version: written.Version, Body: "b" + exact})
	if kerr := wantKnowledgeError(t, err, KnowledgePageTooLarge); kerr.Message != "page would be 1048577 bytes; the limit is 1048576" {
		t.Fatalf("message %q", kerr.Message)
	}
	if mustRead(t, file) != small || writeCount(t, f) != writes {
		t.Fatal("a refused edit changed the page or recorded a write")
	}
	written, err = f.svc.Edit(ctx, agentActor, EditPage{Path: written.Path, Version: written.Version, Body: exact})
	if err != nil {
		t.Fatal(err)
	}
	if size := len(mustRead(t, file)); size != limit {
		t.Fatalf("size %d", size)
	}

	// An append: measure what a section adds, then fill to the limit.
	log, err := f.svc.Create(ctx, agentActor, CreatePage{Title: "Log", Body: "x"})
	if err != nil {
		t.Fatal(err)
	}
	logFile := filepath.Join(f.vault, "general", "Log.md")
	before := len(mustRead(t, logFile))
	if _, err := f.svc.Append(ctx, agentActor, AppendPage{Path: log.Path, Text: "y"}); err != nil {
		t.Fatal(err)
	}
	now := len(mustRead(t, logFile))
	section := now - before - 1 // what a section adds besides its text
	room := limit - now - section
	writes = writeCount(t, f)
	content := mustRead(t, logFile)
	_, err = f.svc.Append(ctx, agentActor, AppendPage{Path: log.Path, Text: strings.Repeat("z", room+1)})
	if kerr := wantKnowledgeError(t, err, KnowledgePageTooLarge); kerr.Message != "page would be 1048577 bytes; the limit is 1048576" {
		t.Fatalf("message %q", kerr.Message)
	}
	if mustRead(t, logFile) != content || writeCount(t, f) != writes {
		t.Fatal("a refused append changed the page or recorded a write")
	}
	if _, err := f.svc.Append(ctx, agentActor, AppendPage{Path: log.Path, Text: strings.Repeat("z", room)}); err != nil {
		t.Fatal(err)
	}
	if size := len(mustRead(t, logFile)); size != limit {
		t.Fatalf("size %d", size)
	}
}
