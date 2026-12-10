package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/obsidianvault"
	"github.com/cpave3/legato/internal/engine/store"
)

// searchPaths is the paths a search found, in its order.
func searchPaths(t *testing.T, f *knowledgeFixture, q SearchQuery) []string {
	t.Helper()
	results, err := f.svc.Search(context.Background(), q)
	if err != nil {
		t.Fatalf("search %+v: %v", q, err)
	}
	paths := []string{}
	for _, r := range results {
		paths = append(paths, r.Path)
	}
	return paths
}

// createPage creates a page through the service, failing the test if it
// cannot.
func createPage(t *testing.T, f *knowledgeFixture, in CreatePage) WrittenPage {
	t.Helper()
	written, err := f.svc.Create(context.Background(), agentActor, in)
	if err != nil {
		t.Fatalf("create %+v: %v", in, err)
	}
	return written
}

func TestAPageJustCreatedIsFoundByTheNextSearch(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	written := createPage(t, f, CreatePage{Title: "Deploy notes", Body: "We deploy with a **blue** green switch on Tuesdays.", Tags: []string{"ops", "Release/Weekly"}})

	results, err := f.svc.Search(context.Background(), SearchQuery{Query: "switch"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results %+v", results)
	}
	r := results[0]
	if r.Path != "general/Deploy notes.md" || r.Title != "Deploy notes" || r.Version != written.Version || r.Conflicted {
		t.Fatalf("result %+v", r)
	}
	if len(r.Tags) != 2 || r.Tags[0] != "ops" || r.Tags[1] != "Release/Weekly" {
		t.Fatalf("tags %v", r.Tags)
	}
	if r.Updated != knowledgeNow.UTC().Format("2006-01-02T15:04:05Z07:00") {
		t.Fatalf("updated %q", r.Updated)
	}
	// The page's own bold is kept as written; only the match is marked.
	if r.Snippet != "We deploy with a **blue** green **switch** on Tuesdays." {
		t.Fatalf("snippet %q", r.Snippet)
	}
}

// indexRow puts a page's row straight into the index, so each column can
// hold the word searched for on its own.
func indexRow(t *testing.T, f *knowledgeFixture, page store.KnowledgePage) {
	t.Helper()
	page.Root = f.svc.RootKey(context.Background())
	page.PathKey = obsidianvault.Fold(page.Path)
	page.BaseKey = page.PathKey
	page.ChangeKey, page.Version, page.IndexedAt = "k", "sha256:"+page.Path, knowledgeNow
	if err := f.db.UpsertKnowledgePage(context.Background(), page, nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestATitleMatchRanksAboveTagsHeadingsPathAndBody(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	filler := "lorem ipsum dolor"
	indexRow(t, f, store.KnowledgePage{Path: "f/body.md", Title: "body", Body: "zebra " + filler})
	indexRow(t, f, store.KnowledgePage{Path: "zebra/path.md", Title: "path", Body: filler})
	indexRow(t, f, store.KnowledgePage{Path: "f/headings.md", Title: "headings", Headings: []string{"zebra"}, Body: filler})
	indexRow(t, f, store.KnowledgePage{Path: "f/tags.md", Title: "tags", Tags: []store.KnowledgeTag{{Key: "zebra", Display: "zebra"}}, Body: filler})
	indexRow(t, f, store.KnowledgePage{Path: "f/title.md", Title: "zebra", Body: filler})
	for _, name := range []string{"a", "b", "c", "d", "e", "g"} {
		indexRow(t, f, store.KnowledgePage{Path: "f/" + name + ".md", Title: name, Body: filler})
	}
	got := strings.Join(searchPaths(t, f, SearchQuery{Query: "zebra"}), " ")
	if got != "f/title.md f/tags.md f/headings.md zebra/path.md f/body.md" {
		t.Fatalf("order %s", got)
	}
}

func TestPagesThatMatchEquallyAreInPathOrder(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	for _, title := range []string{"b", "C", "a"} {
		indexRow(t, f, store.KnowledgePage{Path: "f/" + title + ".md", Title: title, Body: "same words"})
	}
	if got := strings.Join(searchPaths(t, f, SearchQuery{Query: "same"}), " "); got != "f/C.md f/a.md f/b.md" {
		t.Fatalf("order %s", got)
	}
}

func TestSearchSyntaxTypedIntoAQueryIsNeverAnError(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	createPage(t, f, CreatePage{Title: "Deploys", Folder: "ops", Body: "deploy and then switch"})
	for _, query := range []string{`"deploy"`, `deploy AND switch`, `NEAR(deploy switch)`, `dep*`, `(deploy`, `deploy)`, `-`, `()`, `title:deploy`,
		`^deploy`, `deploy OR`, `NOT`, `"`, `#`, `!!`, `…`, `&`, `C++`, `foo-bar`, `"unbalanced`, `{body}: x`} {
		if _, err := f.svc.Search(context.Background(), SearchQuery{Query: query}); err != nil {
			t.Errorf("%q: %v", query, err)
		}
	}
	// AND is a word like any other, matched as a prefix.
	if got := searchPaths(t, f, SearchQuery{Query: `deploy AND switch`}); len(got) != 1 {
		t.Fatalf("deploy AND switch found %v", got)
	}
	// With no word to match, the folder alone lists its pages.
	for _, query := range []string{"", "-", "()", "# !!"} {
		if got := searchPaths(t, f, SearchQuery{Query: query, Folder: "ops"}); len(got) != 1 || got[0] != "ops/Deploys.md" {
			t.Fatalf("%q in ops found %v", query, got)
		}
	}
}

func TestAnEmptyQueryWithNoFilterFindsNothing(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	createPage(t, f, CreatePage{Title: "Deploys", Body: "x"})
	for _, q := range []SearchQuery{{}, {Query: "-"}, {Folder: "/"}, {Tags: []string{"#/", "/"}}} {
		if got := searchPaths(t, f, q); len(got) != 0 {
			t.Fatalf("%+v found %v", q, got)
		}
	}
}

func TestWordsMatchByStemPrefixAndWithoutAccents(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	createPage(t, f, CreatePage{Title: "Incident", Body: "We rolled back the release."})
	createPage(t, f, CreatePage{Title: "Runbook", Body: "Rollback steps for the database."})
	createPage(t, f, CreatePage{Title: "Lunch", Body: "The café on the corner."})
	for query, want := range map[string]string{
		"rolling back": "general/Incident.md",
		"roll":         "general/Incident.md general/Runbook.md",
		"ru":           "general/Runbook.md",
		"cafe":         "general/Lunch.md",
		"CAFÉ":         "general/Lunch.md",
	} {
		got := searchPaths(t, f, SearchQuery{Query: query})
		sort.Strings(got)
		if strings.Join(got, " ") != want {
			t.Errorf("%q found %v, want %s", query, got, want)
		}
	}
}

func TestTagFiltersMatchNestedTagsAndRequireEveryTag(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	createPage(t, f, CreatePage{Title: "Reading", Body: "x", Tags: []string{"inbox/to-read", "Work"}})
	createPage(t, f, CreatePage{Title: "Plain", Body: "x", Tags: []string{"inbox"}})
	createPage(t, f, CreatePage{Title: "Other", Body: "x", Tags: []string{"inboxes", "work"}})
	createPage(t, f, CreatePage{Title: "Odd", Body: "x", Tags: []string{"in_box/x"}})
	createPage(t, f, CreatePage{Title: "Odder", Body: "x", Tags: []string{"inXbox/y"}})
	for _, c := range []struct {
		tags []string
		want string
	}{
		{[]string{"inbox"}, "general/Plain.md general/Reading.md"},
		{[]string{"#INBOX/"}, "general/Plain.md general/Reading.md"},
		{[]string{"inbox/to-read"}, "general/Reading.md"},
		{[]string{"inbox", "work"}, "general/Reading.md"},
		{[]string{"inbox", "#/"}, "general/Plain.md general/Reading.md"},
		{[]string{"in%"}, ""},
		{[]string{"in_box"}, "general/Odd.md"},
	} {
		got := searchPaths(t, f, SearchQuery{Tags: c.tags})
		sort.Strings(got)
		if strings.Join(got, " ") != c.want {
			t.Errorf("tags %q found %v, want %q", c.tags, got, c.want)
		}
	}
}

func TestAFolderFilterMatchesWholeSegmentsAtAnyDepth(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	createPage(t, f, CreatePage{Title: "Top", Folder: "Projects", Body: "plan"})
	createPage(t, f, CreatePage{Title: "Deep", Folder: "Projects/a", Body: "plan"})
	createPage(t, f, CreatePage{Title: "Near", Folder: "projects2", Body: "plan"})
	createPage(t, f, CreatePage{Title: "Mine", Folder: "myXnotes", Body: "plan"})
	for _, c := range []struct{ folder, want string }{
		{"projects", "Projects/Top.md Projects/a/Deep.md"},
		{"/PROJECTS/", "Projects/Top.md Projects/a/Deep.md"},
		{"projects/a", "Projects/a/Deep.md"},
		{"my_notes", ""},
		{"/", "Projects/Top.md Projects/a/Deep.md myXnotes/Mine.md projects2/Near.md"},
	} {
		got := searchPaths(t, f, SearchQuery{Query: "plan", Folder: c.folder})
		sort.Strings(got)
		if strings.Join(got, " ") != c.want {
			t.Errorf("folder %q found %v, want %q", c.folder, got, c.want)
		}
	}
	for _, folder := range []string{"..", "projects/../x", "./projects", "projects/.", `projects\a`} {
		_, err := f.svc.Search(context.Background(), SearchQuery{Query: "plan", Folder: folder})
		wantKnowledgeError(t, err, KnowledgeInvalidPath)
	}
}

func TestAnEmptyQueryListsTheNewestPagesFirst(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	now := knowledgeNow
	f.svc = NewKnowledgeService(f.db, f.settings, KnowledgeOptions{DataDir: f.dataDir, InstanceID: "inst-1", Now: func() time.Time { return now }})
	for i, title := range []string{"First", "Second", "Third"} {
		now = knowledgeNow.Add(time.Duration(i) * time.Minute)
		createPage(t, f, CreatePage{Title: title, Folder: "log", Body: "x"})
	}
	if got := strings.Join(searchPaths(t, f, SearchQuery{Folder: "log"}), " "); got != "log/Third.md log/Second.md log/First.md" {
		t.Fatalf("order %s", got)
	}
	if got := strings.Join(searchPaths(t, f, SearchQuery{Folder: "log", Limit: 2}), " "); got != "log/Third.md log/Second.md" {
		t.Fatalf("limited %s", got)
	}
}

func TestARecentSearchWithNoWordsListsTheNewestPagesOfEveryFolder(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	now := knowledgeNow
	f.svc = NewKnowledgeService(f.db, f.settings, KnowledgeOptions{DataDir: f.dataDir, InstanceID: "inst-1", Now: func() time.Time { return now }})
	for i, folder := range []string{"log", "ops"} {
		now = knowledgeNow.Add(time.Duration(i) * time.Minute)
		createPage(t, f, CreatePage{Title: "Notes", Folder: folder, Body: "x"})
	}
	if got := strings.Join(searchPaths(t, f, SearchQuery{Recent: true}), " "); got != "ops/Notes.md log/Notes.md" {
		t.Fatalf("recent pages %s", got)
	}
}

func TestSearchFindsTenPagesUnlessAskedAndNeverMoreThanFifty(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	for i := range 55 {
		indexRow(t, f, store.KnowledgePage{Path: fmt.Sprintf("f/p%02d.md", i), Title: fmt.Sprintf("p%02d", i), Body: "alpha"})
	}
	for limit, want := range map[int]int{0: 10, -1: 10, 3: 3, 50: 50, 51: 50, 1000: 50} {
		if got := searchPaths(t, f, SearchQuery{Query: "alpha", Limit: limit}); len(got) != want {
			t.Errorf("limit %d found %d", limit, len(got))
		}
	}
}

func TestASnippetIsTheBodysStartWhenTheBodyDidNotMatch(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	long := strings.Repeat("é", 150) + " " + strings.Repeat("b", 100)
	createPage(t, f, CreatePage{Title: "Zebra", Body: "Short body.\n"})
	createPage(t, f, CreatePage{Title: "Zebra long", Body: long})
	results, err := f.svc.Search(context.Background(), SearchQuery{Query: "zebra"})
	if err != nil {
		t.Fatal(err)
	}
	snippets := map[string]string{}
	for _, r := range results {
		snippets[r.Title] = r.Snippet
	}
	if snippets["Zebra"] != "Short body." {
		t.Fatalf("snippet %q", snippets["Zebra"])
	}
	if want := string([]rune(long)[:200]) + "…"; snippets["Zebra long"] != want {
		t.Fatalf("snippet %q", snippets["Zebra long"])
	}
}

func TestSearchOnlyFindsTheCurrentRootsPages(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	createPage(t, f, CreatePage{Title: "Deploys", Body: "x"})
	if err := os.Mkdir(filepath.Join(f.vault, "Other"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.settings.set(obsidianAt(f.vault, "Other"))
	if got := searchPaths(t, f, SearchQuery{Query: "deploys"}); len(got) != 0 {
		t.Fatalf("found %v under another root", got)
	}
}

func TestSearchSaysWhenThereIsNoKnowledgeBaseOrItCannotBeReached(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	f.settings.set(obsidianAt(f.vault, "Nope"))
	_, err := f.svc.Search(ctx, SearchQuery{Query: "x"})
	if kerr := wantKnowledgeError(t, err, KnowledgeUnavailable); kerr.Message != f.svc.Health(ctx).Detail {
		t.Fatalf("message %q", kerr.Message)
	}
	f.settings.set(config.KnowledgeConfig{})
	_, err = f.svc.Search(ctx, SearchQuery{})
	wantKnowledgeError(t, err, KnowledgeOff)
}
