package service

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
)

// readPage reads a page through the service, failing the test if it
// cannot.
func readPage(t *testing.T, f *knowledgeFixture, path string) KnowledgePageView {
	t.Helper()
	view, err := f.svc.Read(context.Background(), path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return view
}

// outgoing is a page's links as "raw → path", "raw → unresolved" for one
// that is not, one per line.
func outgoing(view KnowledgePageView) string {
	lines := make([]string, len(view.Links))
	for i, link := range view.Links {
		target := "unresolved"
		if link.Path != nil {
			target = *link.Path
		}
		if link.Resolved != (link.Path != nil) {
			target += fmt.Sprintf(" (resolved %v)", link.Resolved)
		}
		lines[i] = link.Raw + " → " + target
	}
	return strings.Join(lines, "\n")
}

// incoming is a page's backlinks as "path:line", one per line.
func incoming(view KnowledgePageView) string {
	lines := make([]string, len(view.Backlinks))
	for i, back := range view.Backlinks {
		lines[i] = fmt.Sprintf("%s:%d", back.Path, back.Line)
	}
	return strings.Join(lines, "\n")
}

func TestAReadGivesAPagesLinksAndTheLinksToIt(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	createPage(t, f, CreatePage{Title: "Deploys", Body: "See [[Rollback]] and [[Nowhere]].\n"})
	createPage(t, f, CreatePage{Title: "Rollback", Body: "How to roll back."})

	deploys := readPage(t, f, "general/Deploys")
	if got := outgoing(deploys); got != "[[Rollback]] → general/Rollback.md\n[[Nowhere]] → unresolved" {
		t.Fatalf("links:\n%s", got)
	}
	rollback := readPage(t, f, "general/Rollback")
	if got := incoming(rollback); !strings.HasPrefix(got, "general/Deploys.md:") || strings.Contains(got, "\n") {
		t.Fatalf("backlinks:\n%s", got)
	}
	if rollback.BacklinksTotal != 1 || rollback.BacklinksTruncated {
		t.Fatalf("total %d, truncated %v", rollback.BacklinksTotal, rollback.BacklinksTruncated)
	}
}

// useFolder makes the vault's folder kb the knowledge root.
func useFolder(f *knowledgeFixture, folder string) {
	cfg := f.settings.cfg
	cfg.Obsidian.Folder = folder
	f.settings.set(cfg)
}

// A link that lands in the vault outside the knowledge root, on a file
// there, is unresolved: it never falls through to a page of the same name
// inside the root. ../ resolves when it lands on a page under the root.
func TestALinkOutsideTheKnowledgeRootIsUnresolved(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	useFolder(f, "kb")
	writeOnDisk(t, f, "other/Note.md", "outside the root\n")
	writeOnDisk(t, f, "kb/archive/other/Note.md", "inside\n")
	writeOnDisk(t, f, "kb/Shared.md", "shared\n")
	writeOnDisk(t, f, "kb/general/A.md", "[[/other/Note]]\n[[other/Note]]\n[[../../other/Note]]\n[[../Shared]]\n[[../../gone/Shared]]\n[[/kb/Shared]]\n[[archive/other/Note]]\n")
	mustScan(t, f)

	want := strings.Join([]string{
		"[[/other/Note]] → unresolved",
		"[[other/Note]] → unresolved",
		"[[../../other/Note]] → unresolved",
		"[[../Shared]] → Shared.md",
		"[[../../gone/Shared]] → unresolved",
		"[[/kb/Shared]] → Shared.md",
		"[[archive/other/Note]] → archive/other/Note.md",
	}, "\n")
	if got := outgoing(readPage(t, f, "general/A")); got != want {
		t.Fatalf("links:\n%s\nwant:\n%s", got, want)
	}
}

// Of several pages with a link's name, the one in the source's own folder
// wins, then the shortest path; equal lengths leave it unresolved. A page
// that comes or goes changes the links to its name with no write to their
// pages.
func TestAnAmbiguousNameResolvesToTheSourcesFolderThenTheShortestPath(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	for _, p := range []string{"Note.md", "a/Note.md", "a/b/Note.md", "x/Same.md", "y/Same.md", "q/Solo.md"} {
		writeOnDisk(t, f, p, "page\n")
	}
	writeOnDisk(t, f, "a/Src.md", "[[Note]]\n")
	writeOnDisk(t, f, "c/Src.md", "[[Note]] [[b/Note]]\n[[Same]]\n[[Solo#Usage|solo]] ![[Solo#^block]]\n")
	mustScan(t, f)

	if got := outgoing(readPage(t, f, "a/Src")); got != "[[Note]] → a/Note.md" {
		t.Fatalf("a/Src:\n%s", got)
	}
	want := "[[Note]] → Note.md\n[[b/Note]] → a/b/Note.md\n[[Same]] → unresolved\n[[Solo#Usage|solo]] → q/Solo.md\n![[Solo#^block]] → q/Solo.md"
	if got := outgoing(readPage(t, f, "c/Src")); got != want {
		t.Fatalf("c/Src:\n%s\nwant:\n%s", got, want)
	}
	if got := incoming(readPage(t, f, "a/b/Note")); got != "c/Src.md:1" {
		t.Fatalf("backlinks of a/b/Note:\n%s", got)
	}

	// A page in the source's folder wins the tie; a second Solo of the
	// same length makes that link ambiguous.
	createPage(t, f, CreatePage{Folder: "c", Title: "Same", Body: "here"})
	createPage(t, f, CreatePage{Folder: "p", Title: "Solo", Body: "another"})
	want = "[[Note]] → Note.md\n[[b/Note]] → a/b/Note.md\n[[Same]] → c/Same.md\n[[Solo#Usage|solo]] → unresolved\n![[Solo#^block]] → unresolved"
	view := readPage(t, f, "c/Src")
	if got := outgoing(view); got != want {
		t.Fatalf("after creating c/Same and p/Solo:\n%s\nwant:\n%s", got, want)
	}
	if solo := view.Links[3]; solo.Target != "Solo" || solo.Subpath != "Usage" || solo.Display != "solo" || solo.Kind != "wikilink" || solo.Line != 3 {
		t.Fatalf("the Solo link = %+v", solo)
	}
	if block := view.Links[4]; block.Target != "Solo" || block.Subpath != "^block" || block.Kind != "embed" {
		t.Fatalf("the embed = %+v", block)
	}
	if got := incoming(readPage(t, f, "c/Same")); got != "c/Src.md:2" {
		t.Fatalf("backlinks of c/Same:\n%s", got)
	}
}

// A page written and removed on disk changes the links: its own are
// indexed by the scan that finds it, and those to it are unresolved after
// the scan that finds it gone.
func TestAScanIndexesLinksOfPagesWrittenAndRemovedOnDisk(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	createPage(t, f, CreatePage{Title: "Deploys", Body: "See [[Runbook]] and [[Deploys]]."})
	runbook := writeOnDisk(t, f, "ops/Runbook.md", "Back to [[Deploys]].\n")
	mustScan(t, f)

	if got := outgoing(readPage(t, f, "ops/Runbook")); got != "[[Deploys]] → general/Deploys.md" {
		t.Fatalf("the new page's links:\n%s", got)
	}
	// A page's link to itself is among its backlinks (on a line after
	// Legato's frontmatter).
	if got := incoming(readPage(t, f, "general/Deploys")); !strings.HasPrefix(got, "general/Deploys.md:") || !strings.HasSuffix(got, "\nops/Runbook.md:1") {
		t.Fatalf("backlinks of Deploys:\n%s", got)
	}

	if err := os.Remove(runbook); err != nil {
		t.Fatal(err)
	}
	mustScan(t, f)
	if got := outgoing(readPage(t, f, "general/Deploys")); got != "[[Runbook]] → unresolved\n[[Deploys]] → general/Deploys.md" {
		t.Fatalf("after the target went:\n%s", got)
	}
}

// Pages indexed before links were have no link rows; the backfill empties
// their change keys, and the next scan indexes them again with their
// links.
func TestAScanGivesPagesIndexedBeforeLinksTheirLinks(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	writeOnDisk(t, f, "Old.md", "[[Target]]\n")
	writeOnDisk(t, f, "Target.md", "target\n")
	mustScan(t, f)
	ctx := context.Background()
	root := f.svc.RootKey(ctx)
	for _, p := range []string{"Old.md", "Target.md"} {
		page, err := f.db.KnowledgePageByKey(ctx, root, strings.ToLower(p))
		if err != nil {
			t.Fatal(err)
		}
		// As an older Legato left it, after the backfill migration.
		page.ChangeKey, page.Links = "", nil
		if err := f.db.UpsertKnowledgePage(ctx, page, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	if links, err := f.db.KnowledgeLinksOf(ctx, root, "old.md", 10); err != nil || len(links.Links) != 0 {
		t.Fatalf("before the scan: %+v, %v", links, err)
	}
	mustScan(t, f)
	if links, err := f.db.KnowledgeLinksOf(ctx, root, "old.md", 10); err != nil || len(links.Links) != 1 || links.Links[0].TargetPath.String != "Target.md" {
		t.Fatalf("after the scan: %+v, %v", links, err)
	}
}

// At most 200 backlinks are given, with how many there are.
func TestAReadGivesAtMost200Backlinks(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	writeOnDisk(t, f, "Hub.md", "hub\n")
	writeOnDisk(t, f, "Many.md", strings.Repeat("[[Hub]]\n", 201))
	mustScan(t, f)
	hub := readPage(t, f, "Hub")
	if len(hub.Backlinks) != 200 || hub.BacklinksTotal != 201 || !hub.BacklinksTruncated || hub.Backlinks[199].Line != 200 {
		t.Fatalf("%d backlinks of %d, truncated %v", len(hub.Backlinks), hub.BacklinksTotal, hub.BacklinksTruncated)
	}
}

// A link's path is cleaned before it is classified: ./ is relative only,
// sub/../Note is the bare name Note, a trailing / is dropped, and a
// dot-suffix that is not .md is part of the name.
func TestALinksPathIsCleanedBeforeItIsResolved(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	for _, p := range []string{"Note.md", "d/Note.md", "Note.v2.md"} {
		writeOnDisk(t, f, p, "page\n")
	}
	writeOnDisk(t, f, "d/e/S.md", "[[./Note]]\n[[sub/../Note]]\n[[Note.v2]]\n[[../Note/]]\n[[NOTE.MD]]\n")
	mustScan(t, f)
	want := "[[./Note]] → unresolved\n[[sub/../Note]] → Note.md\n[[Note.v2]] → Note.v2.md\n[[../Note/]] → d/Note.md\n[[NOTE.MD]] → Note.md"
	if got := outgoing(readPage(t, f, "d/e/S")); got != want {
		t.Fatalf("links:\n%s\nwant:\n%s", got, want)
	}
}
