package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/obsidianmd"
)

// laterNow is the clock of a write after the page was created.
var laterNow = time.Date(2026, 12, 6, 9, 30, 0, 0, time.Local)

// laterService is another service on the fixture's database, vault and data
// folder whose clock reads laterNow.
func (f *knowledgeFixture) laterService() *KnowledgeService {
	return NewKnowledgeService(f.db, f.settings, KnowledgeOptions{
		DataDir: f.dataDir, InstanceID: "inst-2", Now: func() time.Time { return laterNow },
	})
}

var editor = KnowledgeActor{Task: "T2", Execution: "ex-2", AgentTool: "codex"}

func writePage(t *testing.T, f *knowledgeFixture, name, content string) string {
	t.Helper()
	path := filepath.Join(f.vault, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return versionOf([]byte(content))
}

func TestAnEditRewritesTheBodyAndKeepsEveryOtherProperty(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	created, err := f.svc.Create(ctx, agentActor, CreatePage{Title: "Deploys", Body: "Old text.", Tags: []string{"ops"}})
	if err != nil {
		t.Fatal(err)
	}
	// The operator adds a property in Obsidian, with a comment, before tags.
	file := filepath.Join(f.vault, "general", "Deploys.md")
	content := strings.Replace(mustRead(t, file), "tags:", "owner: ops-team # who to ask\ntags:", 1)
	version := writePage(t, f, "general/Deploys.md", content)
	if version == created.Version {
		t.Fatal("the operator's change did not change the version")
	}

	written, err := f.laterService().Edit(ctx, editor, EditPage{Path: "general/Deploys.md", Version: version, Body: "New text.\n"})
	if err != nil {
		t.Fatal(err)
	}
	want := `---
created: 2026-12-05T14:03:00
updated: 2026-12-06T09:30:00
owner: ops-team # who to ask
tags:
  - ops
legato:
  created_by:
    instance: inst-1
    task: T1
    execution: ex-1
    agent_tool: claude-code
    repo: owner/name
  updated_by:
    instance: inst-2
    task: T2
    execution: ex-2
    agent_tool: codex
---

New text.
`
	got := mustRead(t, file)
	if got != want {
		t.Fatalf("file:\n%s\nwant:\n%s", got, want)
	}
	if written.Path != "general/Deploys.md" || written.Version != versionOf([]byte(got)) || written.URL == "" {
		t.Fatalf("written %+v", written)
	}
}

func TestAnEditOfAPageChangedSinceItWasReadIsAVersionConflict(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(string) string{
		"body":             func(s string) string { return s + "More from Obsidian.\n" },
		"frontmatter only": func(s string) string { return strings.Replace(s, "tags:", "status: draft\ntags:", 1) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newKnowledgeFixture(t)
			ctx := context.Background()
			read, err := f.svc.Create(ctx, agentActor, CreatePage{Title: "Deploys", Body: "Old text."})
			if err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(f.vault, "general", "Deploys.md")
			now := change(mustRead(t, file))
			current := writePage(t, f, "general/Deploys.md", now)

			_, err = f.svc.Edit(ctx, editor, EditPage{Path: "general/deploys", Version: read.Version, Body: "Mine."})
			kerr := wantKnowledgeError(t, err, KnowledgeVersionConflict)
			view, _ := f.svc.Read(ctx, "general/Deploys")
			if kerr.Path != "general/Deploys.md" || kerr.Version != current || kerr.Body != view.Body || kerr.Message != "the page changed since you read it" {
				t.Fatalf("conflict %+v", kerr)
			}
			if mustRead(t, file) != now {
				t.Fatal("the file changed")
			}
		})
	}
}

func TestAnEditsTagsReplaceClearOrLeaveTheList(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, c := range map[string]struct {
		tags *[]string
		want string
	}{
		"given":   {&[]string{"#Release", "", "release", "ops/deploy"}, "tags:\n  - Release\n  - ops/deploy\n"},
		"empty":   {&[]string{}, "tags: []\n"},
		"omitted": {nil, "tags:\n  - ops\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newKnowledgeFixture(t)
			read, err := f.svc.Create(ctx, agentActor, CreatePage{Title: "Deploys", Body: "x", Tags: []string{"ops"}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.svc.Edit(ctx, editor, EditPage{Path: read.Path, Version: read.Version, Body: "x", Tags: c.tags}); err != nil {
				t.Fatal(err)
			}
			got := mustRead(t, filepath.Join(f.vault, "general", "Deploys.md"))
			if !strings.Contains(got, "updated: 2026-12-05T14:03:00\n"+c.want+"legato:\n") {
				t.Fatalf("file:\n%s", got)
			}
		})
	}
}

// A page made in Obsidian, with no frontmatter, gets updated and
// legato.updated_by only: Legato did not create it. A new tags key goes at
// the end.
func TestEditingAPageWithNoFrontmatterAddsLegatosUpdateOnly(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	version := writePage(t, f, "Inbox.md", "Written in Obsidian.\n")
	tags := []string{"inbox"}
	written, err := f.svc.Edit(context.Background(), editor, EditPage{Path: "inbox", Version: version, Body: "Rewritten.", Tags: &tags})
	if err != nil {
		t.Fatal(err)
	}
	want := "---\nupdated: 2026-12-05T14:03:00\nlegato:\n  updated_by:\n    instance: inst-1\n    task: T2\n    execution: ex-2\n    agent_tool: codex\ntags:\n  - inbox\n---\n\nRewritten.\n"
	if got := mustRead(t, filepath.Join(f.vault, "Inbox.md")); got != want || written.Path != "Inbox.md" {
		t.Fatalf("file:\n%q\nwant:\n%q (path %q)", got, want, written.Path)
	}
}

// An edit that sends back the body it read leaves the body byte for byte;
// it still writes, with a new updated.
func TestAnEditOfTheBodyAsReadKeepsItByteForByte(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	body := "# Title\n\nText with trailing blank lines.\n\n\n"
	created, err := f.svc.Create(ctx, agentActor, CreatePage{Title: "Same", Body: body})
	if err != nil {
		t.Fatal(err)
	}
	view, _ := f.svc.Read(ctx, created.Path)
	written, err := f.laterService().Edit(ctx, editor, EditPage{Path: view.Path, Version: view.Version, Body: view.Body})
	if err != nil {
		t.Fatal(err)
	}
	again, _ := f.svc.Read(ctx, created.Path)
	if again.Body != body || written.Version == created.Version || again.Frontmatter["updated"] != "2026-12-06T09:30:00" {
		t.Fatalf("body %q, version %q, updated %v", again.Body, written.Version, again.Frontmatter["updated"])
	}
}

func TestAnEditOfACRLFPageWritesCRLF(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	version := writePage(t, f, "Windows.md", "---\r\nowner: me\r\n---\r\n\r\nOld.\r\n")
	if _, err := f.svc.Edit(context.Background(), editor, EditPage{Path: "Windows.md", Version: version, Body: "One\nTwo\r\n"}); err != nil {
		t.Fatal(err)
	}
	got := mustRead(t, filepath.Join(f.vault, "Windows.md"))
	if strings.Count(got, "\n") != strings.Count(got, "\r\n") || !strings.HasSuffix(got, "---\r\n\r\nOne\r\nTwo\r\n") {
		t.Fatalf("file %q", got)
	}
	// And CRLF sent to an LF page becomes LF.
	version = writePage(t, f, "Unix.md", "Old.\n")
	if _, err := f.svc.Edit(context.Background(), editor, EditPage{Path: "Unix.md", Version: version, Body: "One\r\nTwo"}); err != nil {
		t.Fatal(err)
	}
	if got := mustRead(t, filepath.Join(f.vault, "Unix.md")); strings.Contains(got, "\r") || !strings.HasSuffix(got, "---\n\nOne\nTwo\n") {
		t.Fatalf("file %q", got)
	}
}

func TestAnEditRefusesWhatItCannotDo(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	broken := "---\na: [\n---\nStill here\n"
	version := writePage(t, f, "Broken.md", broken)
	_, err := f.svc.Edit(ctx, editor, EditPage{Path: "Broken", Version: version, Body: "x"})
	wantKnowledgeError(t, err, KnowledgeFrontmatterInvalid)
	if mustRead(t, filepath.Join(f.vault, "Broken.md")) != broken {
		t.Fatal("a broken block was rewritten")
	}
	_, err = f.svc.Edit(ctx, editor, EditPage{Path: "Broken", Body: "x"})
	wantKnowledgeError(t, err, KnowledgeInvalidInput)
	_, err = f.svc.Edit(ctx, editor, EditPage{Path: "general/Nothing", Version: version, Body: "x"})
	if kerr := wantKnowledgeError(t, err, KnowledgePageNotFound); kerr.Path != "general/Nothing" {
		t.Fatalf("path %q", kerr.Path)
	}
	if _, err := os.Stat(filepath.Join(f.vault, "general")); !os.IsNotExist(err) {
		t.Fatal("an edit of a missing page made something")
	}
}

func TestAnEditFindsThePageInAnySpellingButNotWhenTwoFoldAlike(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	version := writePage(t, f, "general/Café.md", "Old.\n")
	written, err := f.svc.Edit(ctx, editor, EditPage{Path: "GENERAL/café", Version: version, Body: "New."})
	if err != nil {
		t.Fatal(err)
	}
	if written.Path != "general/Café.md" || !strings.HasSuffix(mustRead(t, filepath.Join(f.vault, "general", "Café.md")), "\n\nNew.\n") {
		t.Fatalf("written %+v", written)
	}

	one := writePage(t, f, "Notes.md", "one\n")
	writePage(t, f, "NOTES.md", "two\n")
	_, err = f.svc.Edit(ctx, editor, EditPage{Path: "notes", Version: one, Body: "x"})
	if kerr := wantKnowledgeError(t, err, KnowledgeAmbiguousPath); !strings.Contains(kerr.Message, "Notes.md") || !strings.Contains(kerr.Message, "NOTES.md") {
		t.Fatalf("message %q", kerr.Message)
	}
	// An exact match is used even when a case variant exists.
	if written, err := f.svc.Edit(ctx, editor, EditPage{Path: "Notes.md", Version: one, Body: "x"}); err != nil || written.Path != "Notes.md" {
		t.Fatalf("exact match: %+v, %v", written, err)
	}
}

// An edit or append replaces legato.updated_by (and updated) on a page
// whose other properties alias those values: they keep what they said, and
// the page's frontmatter still parses.
func TestAWriteKeepsWhatAliasesOfTheReplacedValuesSaid(t *testing.T) {
	t.Parallel()
	pages := map[string]struct {
		frontmatter string
		kept        func(map[string]any) any
		want        string
	}{
		"in legato, of updated_by": {
			"legato:\n  updated_by: &last\n    task: T1\n  previous: *last\n",
			func(m map[string]any) any { return m["legato"].(map[string]any)["previous"] },
			"map[task:T1]",
		},
		"in legato, of updated": {
			"updated: &u 2026-12-01T08:00:00\nlegato:\n  seen: *u\n",
			func(m map[string]any) any { return m["legato"].(map[string]any)["seen"] },
			"2026-12-01T08:00:00",
		},
		"outside legato, of updated_by": {
			"legato:\n  updated_by: &last\n    task: T1\nwas: *last\n",
			func(m map[string]any) any { return m["was"] },
			"map[task:T1]",
		},
	}
	for name, page := range pages {
		for _, write := range []string{"edit", "append"} {
			t.Run(name+"/"+write, func(t *testing.T) {
				t.Parallel()
				f := newKnowledgeFixture(t)
				ctx := context.Background()
				version := writePage(t, f, "Aliased.md", "---\n"+page.frontmatter+"---\n\nBody.\n")
				var err error
				if write == "edit" {
					_, err = f.svc.Edit(ctx, editor, EditPage{Path: "Aliased", Version: version, Body: "New.\n"})
				} else {
					_, err = f.svc.Append(ctx, editor, AppendPage{Path: "Aliased", Text: "More."})
				}
				if err != nil {
					t.Fatal(err)
				}
				got := mustRead(t, filepath.Join(f.vault, "Aliased.md"))
				doc := obsidianmd.Parse([]byte(got))
				if doc.FrontmatterErr != nil {
					t.Fatalf("the write left frontmatter that does not parse: %v\n%s", doc.FrontmatterErr, got)
				}
				var fields map[string]any
				if err := doc.Frontmatter.Decode(&fields); err != nil {
					t.Fatal(err)
				}
				updatedBy := fields["legato"].(map[string]any)["updated_by"].(map[string]any)
				if kept := fmt.Sprint(page.kept(fields)); kept != page.want || updatedBy["task"] != "T2" {
					t.Fatalf("kept %s (want %s), updated_by %v, in\n%s", kept, page.want, updatedBy, got)
				}
			})
		}
	}
}
