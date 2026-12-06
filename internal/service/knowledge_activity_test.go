package service

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
)

func TestATaskListsEachPageItWroteWithItsWritesNewestFirst(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	if _, err := f.svc.Create(ctx, agentActor, CreatePage{Title: "Deploy notes", Body: "How we deploy."}); err != nil {
		t.Fatal(err)
	}
	later := f.laterService()
	if _, err := later.Append(ctx, agentActor, AppendPage{Path: "general/Deploy notes", Text: "Deployed v2."}); err != nil {
		t.Fatal(err)
	}
	workflow := KnowledgeActor{Run: "run-7", Step: "log", RelatedTask: "T1"}
	if _, err := later.Create(ctx, workflow, CreatePage{Title: "Run log", Body: "Ran."}); err != nil {
		t.Fatal(err)
	}
	// Another task's page is not this task's.
	if _, err := f.svc.Create(ctx, editor, CreatePage{Title: "Other", Body: "Not T1's."}); err != nil {
		t.Fatal(err)
	}

	pages, err := f.svc.TaskPages(ctx, "T1")
	if err != nil {
		t.Fatal(err)
	}
	first, second := laterNow.UTC().Format(time.RFC3339), knowledgeNow.UTC().Format(time.RFC3339)
	want := []KnowledgePageActivity{
		{
			Path: "general/Run log.md",
			URL:  "obsidian://open?vault=My%20Vault&file=general%2FRun%20log",
			Writes: []KnowledgeWriteActivity{
				{Kind: "create", At: first, RunID: "run-7", StepID: "log"},
			},
		},
		{
			Path: "general/Deploy notes.md",
			URL:  "obsidian://open?vault=My%20Vault&file=general%2FDeploy%20notes",
			Writes: []KnowledgeWriteActivity{
				{Kind: "append", At: first, AgentTool: "claude-code", ExecutionID: "ex-1"},
				{Kind: "create", At: second, AgentTool: "claude-code", ExecutionID: "ex-1"},
			},
		},
	}
	if !reflect.DeepEqual(pages, want) {
		t.Fatalf("pages:\n%+v\nwant:\n%+v", pages, want)
	}
}

func TestAPageMovedOnDiskOrUnderAnotherRootIsGone(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	for _, title := range []string{"Stays", "Moves"} {
		if _, err := f.svc.Create(ctx, agentActor, CreatePage{Title: title, Body: "Text."}); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(filepath.Join(f.vault, "general", "Moves.md"), filepath.Join(f.vault, "general", "Moved.md")); err != nil {
		t.Fatal(err)
	}
	pages, err := f.svc.TaskPages(ctx, "T1")
	if err != nil {
		t.Fatal(err)
	}
	marks := map[string]bool{}
	for _, p := range pages {
		marks[p.Path] = p.Gone
		if p.URL == "" {
			t.Fatalf("%s: no url under the current root", p.Path)
		}
	}
	if !reflect.DeepEqual(marks, map[string]bool{"general/Stays.md": false, "general/Moves.md": true}) {
		t.Fatalf("gone %v", marks)
	}

	// The operator points the knowledge base at a folder in the vault: the
	// pages written under the whole vault are no longer under the root.
	if err := os.Mkdir(filepath.Join(f.vault, "Legato"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.settings.set(config.KnowledgeConfig{Driver: "obsidian", Obsidian: config.KnowledgeObsidianConfig{Vault: f.vault, Folder: "Legato"}})
	if pages, err = f.svc.TaskPages(ctx, "T1"); err != nil {
		t.Fatal(err)
	}
	for _, p := range pages {
		if !p.Gone || p.URL != "" {
			t.Fatalf("%s: gone %v, url %q under another root", p.Path, p.Gone, p.URL)
		}
	}
}

func TestTaskPagesWithoutAKnowledgeBaseIsEmptyAndWithoutItsVaultUnavailable(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	if _, err := f.svc.Create(ctx, agentActor, CreatePage{Title: "Page", Body: "Text."}); err != nil {
		t.Fatal(err)
	}
	if pages, err := f.svc.TaskPages(ctx, "T9"); err != nil || pages != nil {
		t.Fatalf("a task with no writes: %v, %v", pages, err)
	}

	f.settings.set(config.KnowledgeConfig{})
	if pages, err := f.svc.TaskPages(ctx, "T1"); err != nil || pages != nil {
		t.Fatalf("no knowledge base: %v, %v", pages, err)
	}

	f.settings.set(config.KnowledgeConfig{Driver: "obsidian", Obsidian: config.KnowledgeObsidianConfig{Vault: f.vault + "-gone"}})
	_, err := f.svc.TaskPages(ctx, "T1")
	wantKnowledgeError(t, err, KnowledgeUnavailable)
}
