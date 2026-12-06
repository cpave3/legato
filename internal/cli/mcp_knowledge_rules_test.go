package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// checkout makes a folder whose .git names an origin remote.
func checkout(t *testing.T, origin string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	config := "[core]\n\tbare = false\n[remote \"origin\"]\n\turl = " + origin + "\n"
	if err := os.WriteFile(filepath.Join(dir, ".git", "config"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// A page with no folder goes under the repository the agent works in: its
// job clone's, else its task's, else its checkout's origin, skipping one
// that cannot name a folder; general when there is none.
func TestAnAgentsPageWithNoFolderGoesUnderItsRepository(t *testing.T) {
	t.Parallel()
	k := newKnowledgeHost(t)
	k.configure()
	ctx := context.Background()

	clone := filepath.Join(t.TempDir(), "clone")
	execID, cloneToken := k.agent(t, "clone1", "claude-code", "claude-code", clone, nil)
	if _, err := k.s.CreateJobClone(ctx, store.JobClone{ExecutionID: execID, TaskID: "clone1", Repo: "owner/repo", Path: clone, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	_, plainToken := k.agent(t, "plain1", "claude-code", "claude-code", filepath.Join(checkout(t, "git@github.com:o/r.git"), "sub"), nil)
	_, noneToken := k.agent(t, "none01", "claude-code", "claude-code", t.TempDir(), nil)

	// An unsafe job clone repository falls through to the task's.
	dotClone := filepath.Join(t.TempDir(), "dot")
	dotExec, dotToken := k.agent(t, "dot001", "claude-code", "claude-code", dotClone, nil)
	if _, err := k.s.CreateJobClone(ctx, store.JobClone{ExecutionID: dotExec, TaskID: "dot001", Repo: "owner/.github", Path: dotClone, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := k.s.SetCodeContext(ctx, "dot001", &store.CodeContext{Repo: "acme/app"}); err != nil {
		t.Fatal(err)
	}

	for token, want := range map[string]string{
		cloneToken: "owner/repo/Page clone1.md",
		plainToken: "o/r/Page plain1.md",
		noneToken:  "general/Page none01.md",
		dotToken:   "acme/app/Page dot001.md",
	} {
		task := strings.TrimSuffix(want[strings.LastIndex(want, " ")+1:], ".md")
		got := k.call(t, token, "knowledge_create", map[string]any{"title": "Page " + task, "body": "x"})
		if got.IsError || got.Data["path"] != want {
			t.Errorf("%s: %+v, want %s", task, got, want)
		}
	}
}

// Each refusal opens with its code and names what is wrong.
func TestKnowledgeRefusalsNameTheRuleBroken(t *testing.T) {
	t.Parallel()
	k := newKnowledgeHost(t)
	k.configure()
	_, token := k.agent(t, "abc123", "claude-code", "claude-code", "", nil)

	unsafe := k.call(t, token, "knowledge_create", map[string]any{"title": "Why: rollback?", "body": "Because."})
	if !unsafe.IsError || unsafe.Text != "invalid_path: title \"Why: rollback?\" has `:`, `?`; give a name that has none" {
		t.Fatalf("an unsafe title = %q", unsafe.Text)
	}
	named := k.call(t, token, "knowledge_create", map[string]any{"title": "Why: rollback?", "name": "Why rollback", "body": "Because."})
	if named.IsError || named.Data["path"] != "general/Why rollback.md" {
		t.Fatalf("with a name = %+v", named)
	}
	found := k.call(t, token, "knowledge_search", map[string]any{"query": "why rollback"})
	if found.IsError || !strings.HasPrefix(found.Text, "1. general/Why rollback.md") {
		t.Fatalf("search = %q", found.Text)
	}
	read := k.call(t, token, "knowledge_read", map[string]any{"path": "general/Why rollback"})
	if aliases, _ := read.Data["frontmatter"].(map[string]any)["aliases"].([]any); len(aliases) != 1 || aliases[0] != "Why: rollback?" {
		t.Fatalf("aliases = %v", read.Data["frontmatter"])
	}

	long := k.call(t, token, "knowledge_create", map[string]any{"title": "t", "name": strings.Repeat("n", 121), "body": "x"})
	if !long.IsError || !strings.HasPrefix(long.Text, "name_too_long: ") || !strings.Contains(long.Text, "121 characters, over 120") {
		t.Fatalf("a long name = %q", long.Text)
	}
	front := k.call(t, token, "knowledge_create", map[string]any{"title": "Front", "body": "---\ntags: [x]\n---\nText."})
	if !front.IsError || !strings.HasPrefix(front.Text, "body_has_frontmatter: the body starts with frontmatter") {
		t.Fatalf("a body with frontmatter = %q", front.Text)
	}
	big := k.call(t, token, "knowledge_append", map[string]any{"path": "general/Why rollback", "text": strings.Repeat("x", 1<<20)})
	if !big.IsError || !strings.HasPrefix(big.Text, "page_too_large: page would be ") || !strings.Contains(big.Text, "; the limit is 1048576") {
		t.Fatalf("an append past the limit = %q", big.Text)
	}
}
