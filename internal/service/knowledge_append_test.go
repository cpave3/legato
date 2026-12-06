package service

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestAnAppendAddsADatedSectionAndRefreshesTheUpdate(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	created, err := f.svc.Create(ctx, agentActor, CreatePage{Title: "Log", Body: "Started."})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(f.vault, "general", "Log.md")
	before := mustRead(t, file)

	written, err := f.laterService().Append(ctx, editor, AppendPage{Path: "general/log", Text: "Deployed v2.\n\n"})
	if err != nil {
		t.Fatal(err)
	}
	got := mustRead(t, file)
	want := strings.Replace(before, "updated: 2026-12-05T14:03:00", "updated: 2026-12-06T09:30:00", 1)
	want = strings.Replace(want, `  updated_by:
    instance: inst-1
    task: T1
    execution: ex-1
    agent_tool: claude-code
    repo: owner/name
`, `  updated_by:
    instance: inst-2
    task: T2
    execution: ex-2
    agent_tool: codex
`, 1)
	want += "\n## 2026-12-06 09:30 · T2\n\nDeployed v2.\n"
	if got != want {
		t.Fatalf("file:\n%s\nwant:\n%s", got, want)
	}
	if written.Path != "general/Log.md" || written.Version != versionOf([]byte(got)) || written.Version == created.Version {
		t.Fatalf("written %+v", written)
	}
}

// The file is ended with a newline when it lacks one; blank lines at its
// end are kept. A workflow's section names its run, and a marker ends the
// heading line.
func TestAnAppendedSectionFollowsTheFileAsItEnds(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	workflow := KnowledgeActor{Run: "run-7", Step: "log", RelatedTask: "T9"}
	marker := "<!-- legato:run=run-7 step=log -->"
	for page, want := range map[string]string{
		"No newline": "Last line\n\n## 2026-12-05 14:03 · run-7 " + marker + "\n\nOne\nTwo\n",
		"Blank end":  "Last line\n\n\n\n## 2026-12-05 14:03 · run-7 " + marker + "\n\nOne\nTwo\n",
	} {
		content := "Last line"
		if page == "Blank end" {
			content += "\n\n\n"
		}
		writePage(t, f, page+".md", content)
		if _, err := f.svc.Append(ctx, workflow, AppendPage{Path: page, Text: "One\r\nTwo", Marker: marker}); err != nil {
			t.Fatal(err)
		}
		got := mustRead(t, filepath.Join(f.vault, page+".md"))
		if !strings.HasSuffix(got, "---\n"+want) {
			t.Fatalf("%s: file %q", page, got)
		}
		if !strings.Contains(got, "updated_by:\n    instance: inst-1\n    run: run-7\n    step: log\n    task: T9\n") {
			t.Fatalf("%s: frontmatter %q", page, got)
		}
	}
}

func TestAnAppendToACRLFPageWritesCRLF(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	writePage(t, f, "Windows.md", "---\r\nowner: me\r\n---\r\n\r\nOld.")
	if _, err := f.svc.Append(context.Background(), editor, AppendPage{Path: "windows", Text: "One\nTwo\n"}); err != nil {
		t.Fatal(err)
	}
	got := mustRead(t, filepath.Join(f.vault, "Windows.md"))
	if strings.Count(got, "\n") != strings.Count(got, "\r\n") || !strings.HasSuffix(got, "Old.\r\n\r\n## 2026-12-05 14:03 · T2\r\n\r\nOne\r\nTwo\r\n") {
		t.Fatalf("file %q", got)
	}
}

func TestAnAppendRefusesWhatItCannotDo(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	_, err := f.svc.Append(ctx, editor, AppendPage{Path: "general/Nothing", Text: "x"})
	if kerr := wantKnowledgeError(t, err, KnowledgePageNotFound); kerr.Path != "general/Nothing" {
		t.Fatalf("path %q", kerr.Path)
	}
	if entries, _ := os.ReadDir(f.vault); len(entries) != 0 {
		t.Fatalf("an append to a missing page made %v", entries)
	}
	writePage(t, f, "Page.md", "Text\n")
	for _, text := range []string{"", " \n\t"} {
		_, err = f.svc.Append(ctx, editor, AppendPage{Path: "Page", Text: text})
		wantKnowledgeError(t, err, KnowledgeInvalidInput)
	}
	broken := "---\na: [\n---\nStill here\n"
	writePage(t, f, "Broken.md", broken)
	_, err = f.svc.Append(ctx, editor, AppendPage{Path: "Broken", Text: "x"})
	wantKnowledgeError(t, err, KnowledgeFrontmatterInvalid)
	if mustRead(t, filepath.Join(f.vault, "Broken.md")) != broken || mustRead(t, filepath.Join(f.vault, "Page.md")) != "Text\n" {
		t.Fatal("a refused append changed a page")
	}
}

// Two Legatos on one database and vault append to one page at once: both
// sections land whole, one after the other.
func TestTwoLegatosAppendingAtOnceBothLand(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	writePage(t, f, "Log.md", "Log\n")
	services := []*KnowledgeService{f.svc, f.newService()}
	const each = 10
	errs := make(chan error, 2*each)
	var wg sync.WaitGroup
	for i, svc := range services {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := range each {
				_, err := svc.Append(ctx, KnowledgeActor{Task: []string{"TA", "TB"}[i]}, AppendPage{Path: "Log", Text: strings.Repeat("line\n", 50) + "end " + []string{"TA", "TB"}[i] + " " + strconv.Itoa(n)})
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	got := mustRead(t, filepath.Join(f.vault, "Log.md"))
	sections := strings.Split(got, "\n## 2026-12-05 14:03 · ")[1:]
	if len(sections) != 2*each {
		t.Fatalf("%d sections", len(sections))
	}
	for _, section := range sections {
		who := section[:2]
		if !strings.HasPrefix(section, who+"\n\n"+strings.Repeat("line\n", 50)+"end "+who+" ") {
			t.Fatalf("an interleaved section %q", section)
		}
	}
}

func TestEditsAndAppendsRecordTheirWritesWithTheVersionsBeforeAndAfter(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	created, err := f.svc.Create(ctx, agentActor, CreatePage{Title: "Log", Body: "x"})
	if err != nil {
		t.Fatal(err)
	}
	edited, err := f.svc.Edit(ctx, editor, EditPage{Path: created.Path, Version: created.Version, Body: "y"})
	if err != nil {
		t.Fatal(err)
	}
	appended, err := f.svc.Append(ctx, editor, AppendPage{Path: created.Path, Text: "z"})
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		Kind       string `db:"kind"`
		HashBefore string `db:"hash_before"`
		HashAfter  string `db:"hash_after"`
		Task       string `db:"task_id"`
	}
	var rows []row
	if err := f.db.DB().SelectContext(ctx, &rows, `SELECT kind, hash_before, hash_after, task_id FROM knowledge_writes ORDER BY id`); err != nil {
		t.Fatal(err)
	}
	want := []row{
		{"create", "", created.Version, "T1"},
		{"edit", created.Version, edited.Version, "T2"},
		{"append", edited.Version, appended.Version, "T2"},
	}
	if len(rows) != 3 || rows[0] != want[0] || rows[1] != want[1] || rows[2] != want[2] {
		t.Fatalf("writes %+v\nwant %+v", rows, want)
	}
	// The index has the page as it is now.
	var version string
	if err := f.db.DB().GetContext(ctx, &version, `SELECT version FROM knowledge_pages`); err != nil || version != appended.Version {
		t.Fatalf("indexed %q, %v", version, err)
	}
}

// A page appended to but not indexed says so, and that the write must not
// be repeated: an agent never appends twice.
func TestAnAppendWrittenButNotIndexedSaysNotToRepeatIt(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	writePage(t, f, "Log.md", "Log\n")
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	_, err := f.svc.Append(context.Background(), editor, AppendPage{Path: "log", Text: "once"})
	kerr := wantKnowledgeError(t, err, KnowledgeIndexFailed)
	file := mustRead(t, filepath.Join(f.vault, "Log.md"))
	if kerr.Path != "Log.md" || kerr.Version != versionOf([]byte(file)) ||
		kerr.Message != "the page was written (version "+kerr.Version+"); do not repeat the write" {
		t.Fatalf("error %+v", kerr)
	}
	if strings.Count(file, "once") != 1 {
		t.Fatalf("file %q", file)
	}
}
