package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// knowledgeSettings is a configuration the test can change while the
// service runs, as the operator does in Settings.
type knowledgeSettings struct {
	mu  sync.Mutex
	cfg config.KnowledgeConfig
	err error
}

func (k *knowledgeSettings) Effective(context.Context) (*config.Config, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.err != nil {
		return nil, k.err
	}
	cfg := config.Defaults()
	cfg.Knowledge = k.cfg
	return cfg, nil
}

func (k *knowledgeSettings) set(cfg config.KnowledgeConfig) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.cfg = cfg
}

type knowledgeFixture struct {
	svc      *KnowledgeService
	db       *store.Store
	vault    string // the vault folder, named "My Vault"
	dataDir  string
	settings *knowledgeSettings
}

var knowledgeNow = time.Date(2026, 12, 5, 14, 3, 0, 0, time.Local)

// newKnowledgeFixture is a service on a fresh database and an empty vault,
// with the whole vault as the root.
func newKnowledgeFixture(t *testing.T) *knowledgeFixture {
	t.Helper()
	vault := filepath.Join(t.TempDir(), "My Vault")
	if err := os.Mkdir(vault, 0o755); err != nil {
		t.Fatal(err)
	}
	f := &knowledgeFixture{
		db:       storetest.New(t),
		vault:    vault,
		dataDir:  t.TempDir(),
		settings: &knowledgeSettings{cfg: config.KnowledgeConfig{Driver: "obsidian", Obsidian: config.KnowledgeObsidianConfig{Vault: vault}}},
	}
	f.svc = f.newService()
	return f
}

// newService is another service on the same database, vault and data folder.
func (f *knowledgeFixture) newService() *KnowledgeService {
	return NewKnowledgeService(f.db, f.settings, KnowledgeOptions{
		DataDir: f.dataDir, InstanceID: "inst-1", Now: func() time.Time { return knowledgeNow },
	})
}

// agentActor works in no repository, so its pages go under general/.
var agentActor = KnowledgeActor{Task: "T1", Execution: "ex-1", AgentTool: "claude-code"}

func versionOf(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func wantKnowledgeError(t *testing.T, err error, code string) *KnowledgeError {
	t.Helper()
	var kerr *KnowledgeError
	if !errors.As(err, &kerr) || kerr.Code != code {
		t.Fatalf("err = %v, want %s", err, code)
	}
	return kerr
}

func TestACreatedKnowledgePageIsMarkdownWithLegatosFrontmatter(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	actor := agentActor
	actor.Repo = "owner/name"
	written, err := f.svc.Create(context.Background(), actor, CreatePage{
		Title: "Deploy notes", Body: "How we deploy.", Tags: []string{"#ops", "Deploy", "OPS"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if written.Path != "owner/name/Deploy notes.md" {
		t.Fatalf("path %q", written.Path)
	}
	got, err := os.ReadFile(filepath.Join(f.vault, "owner", "name", "Deploy notes.md"))
	if err != nil {
		t.Fatal(err)
	}
	want := `---
created: 2026-12-05T14:03:00
updated: 2026-12-05T14:03:00
tags:
  - ops
  - Deploy
legato:
  created_by:
    instance: inst-1
    task: T1
    execution: ex-1
    agent_tool: claude-code
    repo: owner/name
  updated_by:
    instance: inst-1
    task: T1
    execution: ex-1
    agent_tool: claude-code
    repo: owner/name
---

How we deploy.
`
	if string(got) != want {
		t.Fatalf("file:\n%s\nwant:\n%s", got, want)
	}
	if written.Version != versionOf(got) {
		t.Fatalf("version %q, file is %q", written.Version, versionOf(got))
	}
	if written.URL != "obsidian://open?vault=My%20Vault&file=owner%2Fname%2FDeploy%20notes" {
		t.Fatalf("url %q", written.URL)
	}
}

func TestAPageUnderAFolderOfTheVaultLinksFromTheVaultsTop(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	if err := os.MkdirAll(filepath.Join(f.vault, "Legato", "pages"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.settings.set(config.KnowledgeConfig{Driver: "obsidian", Obsidian: config.KnowledgeObsidianConfig{Vault: f.vault, Folder: "Legato/pages"}})
	written, err := f.svc.Create(context.Background(), agentActor, CreatePage{Title: "Runbook", Folder: "ops/deploys", Body: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if written.Path != "ops/deploys/Runbook.md" {
		t.Fatalf("path %q", written.Path)
	}
	got, err := os.ReadFile(filepath.Join(f.vault, "Legato", "pages", "ops", "deploys", "Runbook.md"))
	if err != nil {
		t.Fatal(err)
	}
	if written.Version != versionOf(got) {
		t.Fatal("version does not match the file")
	}
	if written.URL != "obsidian://open?vault=My%20Vault&file=Legato%2Fpages%2Fops%2Fdeploys%2FRunbook" {
		t.Fatalf("url %q", written.URL)
	}
}

func TestALinkNamesTheFolderAsTheRootDoesHoweverItWasTyped(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	if err := os.MkdirAll(filepath.Join(f.vault, "Legato", "pages"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.settings.set(config.KnowledgeConfig{Driver: "obsidian", Obsidian: config.KnowledgeObsidianConfig{Vault: f.vault, Folder: "./Legato//pages/"}})
	written, err := f.svc.Create(context.Background(), agentActor, CreatePage{Title: "Runbook", Body: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if written.URL != "obsidian://open?vault=My%20Vault&file=Legato%2Fpages%2Fgeneral%2FRunbook" {
		t.Fatalf("url %q", written.URL)
	}
}

func TestCreatingAPageThatExistsInAnySpellingIsPageExists(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	first, err := f.svc.Create(ctx, agentActor, CreatePage{Title: "Café", Body: "one"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Café", "CAFÉ", "café", "Café.md"} {
		_, err := f.svc.Create(ctx, agentActor, CreatePage{Name: name, Body: "two"})
		kerr := wantKnowledgeError(t, err, KnowledgePageExists)
		if kerr.Path != first.Path || kerr.Version != first.Version {
			t.Errorf("%q: exists at %q %q, want %q %q", name, kerr.Path, kerr.Version, first.Path, first.Version)
		}
	}
}

func TestReadingAPageFindsItInAnySpellingAndGivesItsParts(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	written, err := f.svc.Create(ctx, agentActor, CreatePage{Title: "Deploy notes", Body: "# Deploy\n\nSee #release.\n", Tags: []string{"ops"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"general/Deploy notes.md", "GENERAL/deploy NOTES", "general/deploy notes.MD"} {
		view, err := f.svc.Read(ctx, path)
		if err != nil {
			t.Fatalf("%q: %v", path, err)
		}
		if view.Path != "general/Deploy notes.md" || view.Version != written.Version || view.Title != "Deploy notes" {
			t.Fatalf("%q: %+v", path, view)
		}
		if view.Body != "# Deploy\n\nSee #release.\n" {
			t.Fatalf("body %q", view.Body)
		}
		if len(view.Tags) != 2 || view.Tags[0] != "ops" || view.Tags[1] != "release" {
			t.Fatalf("tags %v", view.Tags)
		}
		if view.Frontmatter["created"] != "2026-12-05T14:03:00" {
			t.Fatalf("created %#v", view.Frontmatter["created"])
		}
		by := view.Frontmatter["legato"].(map[string]any)["created_by"].(map[string]any)
		if by["task"] != "T1" || by["instance"] != "inst-1" {
			t.Fatalf("created_by %v", by)
		}
	}
	_, err = f.svc.Read(ctx, "general/Nothing here")
	wantKnowledgeError(t, err, KnowledgePageNotFound)
}

func TestReadingAPageWrittenOutsideLegatoGivesItsValuesAsJSON(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	page := "---\ncount: 3\nratio: 0.5\ndone: true\nnone: null\nwhen: 2026-01-02\nname: '42'\n---\nText\n"
	if err := os.WriteFile(filepath.Join(f.vault, "Outside.md"), []byte(page), 0o644); err != nil {
		t.Fatal(err)
	}
	view, err := f.svc.Read(context.Background(), "outside")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"count": int64(3), "ratio": 0.5, "done": true, "none": nil, "when": "2026-01-02", "name": "42"}
	for key, v := range want {
		if got, ok := view.Frontmatter[key]; !ok || got != v {
			t.Errorf("%s = %#v, want %#v", key, got, v)
		}
	}
	if view.Body != "Text\n" {
		t.Fatalf("body %q", view.Body)
	}
}

func TestReadingAPageWhoseFrontmatterIsBrokenStillAnswers(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	if err := os.WriteFile(filepath.Join(f.vault, "Broken.md"), []byte("---\na: [\n---\nStill here\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	view, err := f.svc.Read(context.Background(), "Broken")
	if err != nil {
		t.Fatal(err)
	}
	if view.Frontmatter != nil || view.FrontmatterError == "" || view.Body != "Still here\n" {
		t.Fatalf("view %+v", view)
	}
}

// A page written outside Legato may hold YAML aliases that refer to
// themselves, or that multiply; reading it gives a frontmatter error, not
// an endless or huge expansion.
func TestReadingAPageWhoseFrontmatterAliasesLoopOrMultiplyStillAnswers(t *testing.T) {
	t.Parallel()
	bomb := "a: &a [x, x, x, x, x, x, x, x, x, x]\n"
	for _, name := range []string{"b", "c", "d", "e", "f"} {
		prev := string(rune(name[0] - 1))
		bomb += name + ": &" + name + " [" + strings.Repeat("*"+prev+", ", 9) + "*" + prev + "]\n"
	}
	for name, front := range map[string]string{
		"loop":     "loop: &loop [*loop]\n",
		"mapping":  "m: &m {self: *m}\n",
		"multiply": bomb,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newKnowledgeFixture(t)
			if err := os.WriteFile(filepath.Join(f.vault, "Aliases.md"), []byte("---\n"+front+"---\nStill here\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			view, err := f.svc.Read(context.Background(), "Aliases")
			if err != nil {
				t.Fatal(err)
			}
			if view.Frontmatter != nil || view.FrontmatterError == "" || view.Body != "Still here\n" {
				t.Fatalf("view %+v", view)
			}
		})
	}
}

func TestNoUsableVaultMeansNoPage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, tc := range map[string]struct {
		cfg  func(vault string) config.KnowledgeConfig
		code string
	}{
		"no driver":     {func(string) config.KnowledgeConfig { return config.KnowledgeConfig{} }, KnowledgeOff},
		"no vault":      {func(string) config.KnowledgeConfig { return config.KnowledgeConfig{Driver: "obsidian"} }, KnowledgeUnavailable},
		"missing vault": {func(v string) config.KnowledgeConfig { return obsidianAt(v+"-gone", "") }, KnowledgeUnavailable},
		"missing root":  {func(v string) config.KnowledgeConfig { return obsidianAt(v, "Nope") }, KnowledgeUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newKnowledgeFixture(t)
			f.settings.set(tc.cfg(f.vault))
			_, err := f.svc.Create(ctx, agentActor, CreatePage{Title: "x"})
			wantKnowledgeError(t, err, tc.code)
			_, err = f.svc.Read(ctx, "general/x")
			wantKnowledgeError(t, err, tc.code)
			if entries, _ := os.ReadDir(f.vault); len(entries) != 0 {
				t.Fatalf("the vault holds %v", entries)
			}
		})
	}
}

func obsidianAt(vault, folder string) config.KnowledgeConfig {
	return config.KnowledgeConfig{Driver: "obsidian", Obsidian: config.KnowledgeObsidianConfig{Vault: vault, Folder: folder}}
}

func TestNoVaultSaysSo(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	f.settings.set(config.KnowledgeConfig{Driver: "obsidian"})
	_, err := f.svc.Create(context.Background(), agentActor, CreatePage{Title: "x"})
	if kerr := wantKnowledgeError(t, err, KnowledgeUnavailable); kerr.Message != "no vault set" {
		t.Fatalf("message %q", kerr.Message)
	}
}

func TestAVaultThatOverlapsTheDataFolderIsRefused(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	for _, vault := range []string{f.dataDir, filepath.Dir(f.dataDir), filepath.Join(f.dataDir, "vault")} {
		_ = os.MkdirAll(vault, 0o755)
		f.settings.set(obsidianAt(vault, ""))
		_, err := f.svc.Create(context.Background(), agentActor, CreatePage{Title: "x"})
		if kerr := wantKnowledgeError(t, err, KnowledgeUnavailable); kerr.Message != "the vault overlaps Legato's data folder" {
			t.Fatalf("%s: message %q", vault, kerr.Message)
		}
		if h := f.svc.Health(context.Background()); h.State != "invalid_folder" {
			t.Fatalf("%s: health %+v", vault, h)
		}
	}
}

func TestASettingSavedWhileTheServiceRunsAppliesToTheNextCall(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	settings := NewSettingsService(f.db, func() (*config.Config, error) { return config.LoadBytes(nil) })
	svc := NewKnowledgeService(f.db, settings, KnowledgeOptions{DataDir: f.dataDir, InstanceID: "inst-1"})
	ctx := context.Background()
	_, err := svc.Create(ctx, agentActor, CreatePage{Title: "x"})
	wantKnowledgeError(t, err, KnowledgeOff)
	for key, value := range map[string]string{"knowledge.driver": `"obsidian"`, "knowledge.obsidian.vault": `"` + f.vault + `"`} {
		if err := settings.Set(ctx, key, []byte(value), "test"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.Create(ctx, agentActor, CreatePage{Title: "x"}); err != nil {
		t.Fatal(err)
	}
}

func TestTwoLegatosCreatingOnePageAtOnceMakeOnePage(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	other := f.newService()
	ctx := context.Background()
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, svc := range []*KnowledgeService{f.svc, other} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = svc.Create(ctx, agentActor, CreatePage{Title: "Race", Body: "body"})
		}()
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
			continue
		}
		wantKnowledgeError(t, err, KnowledgePageExists)
	}
	if ok != 1 {
		t.Fatalf("errors %v, want one success", errs)
	}
	var rows []struct {
		Version string `db:"version"`
	}
	if err := f.db.DB().SelectContext(ctx, &rows, `SELECT version FROM knowledge_pages`); err != nil {
		t.Fatal(err)
	}
	file, _ := os.ReadFile(filepath.Join(f.vault, "general", "Race.md"))
	if len(rows) != 1 || rows[0].Version != versionOf(file) {
		t.Fatalf("index rows %+v, file %s", rows, versionOf(file))
	}
}

func TestEachCreateRecordsOneWriteWithWhoMadeIt(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	written, err := f.svc.Create(ctx, agentActor, CreatePage{Title: "Agent page"})
	if err != nil {
		t.Fatal(err)
	}
	workflow := KnowledgeActor{Run: "run-1", Step: "summarise", RelatedTask: "T9", Task: "ignored", Repo: "owner/name"}
	if _, err := f.svc.Create(ctx, workflow, CreatePage{Title: "Workflow page"}); err != nil {
		t.Fatal(err)
	}
	type row struct {
		Path       string `db:"path"`
		Kind       string `db:"kind"`
		HashBefore string `db:"hash_before"`
		HashAfter  string `db:"hash_after"`
		Instance   string `db:"instance_id"`
		Task       string `db:"task_id"`
		Execution  string `db:"execution_id"`
		AgentTool  string `db:"agent_tool"`
		Run        string `db:"run_id"`
		Step       string `db:"step_id"`
		Repo       string `db:"repo"`
	}
	var rows []row
	if err := f.db.DB().SelectContext(ctx, &rows, `SELECT path, kind, hash_before, hash_after, instance_id, task_id,
		execution_id, agent_tool, run_id, step_id, repo FROM knowledge_writes ORDER BY id`); err != nil {
		t.Fatal(err)
	}
	want := []row{
		{"general/Agent page.md", "create", "", written.Version, "inst-1", "T1", "ex-1", "claude-code", "", "", ""},
		{"owner/name/Workflow page.md", "create", "", rows[len(rows)-1].HashAfter, "inst-1", "T9", "", "", "run-1", "summarise", "owner/name"},
	}
	if len(rows) != 2 || rows[0] != want[0] || rows[1] != want[1] || rows[1].HashAfter == "" {
		t.Fatalf("writes %+v\nwant %+v", rows, want)
	}
	view, err := f.svc.Read(ctx, "owner/name/Workflow page")
	if err != nil {
		t.Fatal(err)
	}
	if view.Path == "" || !strings.Contains(mustRead(t, filepath.Join(f.vault, "owner", "name", "Workflow page.md")),
		"  created_by:\n    instance: inst-1\n    run: run-1\n    step: summarise\n    task: T9\n    repo: owner/name\n") {
		t.Fatal("a workflow's block is not instance, run, step, task, repo")
	}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAPageWrittenButNotIndexedIsIndexFailedAndStays(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	_, err := f.svc.Create(context.Background(), agentActor, CreatePage{Title: "Orphan"})
	if kerr := wantKnowledgeError(t, err, KnowledgeIndexFailed); kerr.Path != "general/Orphan.md" {
		t.Fatalf("path %q", kerr.Path)
	}
	if _, err := os.Stat(filepath.Join(f.vault, "general", "Orphan.md")); err != nil {
		t.Fatal("the file is gone")
	}
}

func TestACreateRefusesWhatCannotBeAPage(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	for name, in := range map[string]CreatePage{
		"no name":    {},
		"empty tag":  {Title: "a", Tags: []string{"#"}},
		"digits tag": {Title: "a", Tags: []string{"2026"}},
		"spaced tag": {Title: "a", Tags: []string{"two words"}},
	} {
		_, err := f.svc.Create(ctx, agentActor, in)
		if kerr := wantKnowledgeError(t, err, KnowledgeInvalidInput); len(in.Tags) > 0 && !strings.Contains(kerr.Message, in.Tags[0]) {
			t.Errorf("%s: message %q does not name the tag", name, kerr.Message)
		}
	}
	_, err := f.svc.Create(ctx, agentActor, CreatePage{Title: "a", Folder: "../out"})
	wantKnowledgeError(t, err, KnowledgeInvalidPath)
	// One .md is dropped from a name that has it.
	written, err := f.svc.Create(ctx, agentActor, CreatePage{Name: "Notes.MD"})
	if err != nil || written.Path != "general/Notes.md" {
		t.Fatalf("written %+v, %v", written, err)
	}
}

func TestKnowledgeHealthSaysWhatIsWrong(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	if h := f.svc.Health(ctx); !h.Configured || h.State != "ok" || h.Root != f.svc.RootKey(ctx) || h.Driver != "obsidian" {
		t.Fatalf("health %+v", h)
	}
	f.settings.set(config.KnowledgeConfig{})
	if h := f.svc.Health(ctx); h.Configured || h.State != "off" {
		t.Fatalf("health %+v", h)
	}
	f.settings.set(config.KnowledgeConfig{Driver: "obsidian"})
	if h := f.svc.Health(ctx); !h.Configured || h.State != "vault_not_set" || h.Detail != "no vault set" || h.Root != "" {
		t.Fatalf("health %+v", h)
	}
	f.settings.set(obsidianAt(f.vault, "Nope"))
	h := f.svc.Health(ctx)
	if h.State != "root_missing" || h.Detail == "" {
		t.Fatalf("health %+v", h)
	}
	_, err := f.svc.Create(ctx, agentActor, CreatePage{Title: "X", Body: "x"})
	if kerr := wantKnowledgeError(t, err, KnowledgeUnavailable); kerr.Message != h.Detail {
		t.Fatalf("knowledge_unavailable says %q, health says %q", kerr.Message, h.Detail)
	}
	f.settings.mu.Lock()
	f.settings.err = errors.New("config.yaml does not parse")
	f.settings.mu.Unlock()
	if h := f.svc.Health(ctx); h.Configured || h.State != "error" || h.Detail != "config.yaml does not parse" {
		t.Fatalf("health %+v", h)
	}
	_, err = f.svc.Read(ctx, "x")
	if kerr := wantKnowledgeError(t, err, KnowledgeUnavailable); kerr.Message != "config.yaml does not parse" {
		t.Fatalf("message %q", kerr.Message)
	}
}

func TestTheRootKeyResolvesLinksEvenForARootNotYetMade(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	link := filepath.Join(t.TempDir(), "linked")
	if err := os.Symlink(f.vault, link); err != nil {
		t.Fatal(err)
	}
	f.settings.set(obsidianAt(link, "later/pages"))
	real, _ := filepath.EvalSymlinks(f.vault)
	if got := f.svc.RootKey(context.Background()); got != filepath.Join(real, "later", "pages") {
		t.Fatalf("root key %q", got)
	}
}

// Configured is whether this instance has a knowledge base at all, read
// live: a driver set is configured even while its vault cannot be used, and
// a configuration that cannot be read is not.
func TestKnowledgeIsConfiguredWhileADriverIsSet(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	if !f.svc.Configured(ctx) {
		t.Fatal("a vault set is not configured")
	}
	f.settings.set(obsidianAt(f.vault+"-gone", ""))
	if !f.svc.Configured(ctx) {
		t.Fatal("a missing vault is not configured")
	}
	f.settings.set(config.KnowledgeConfig{Driver: "obsidian"})
	if !f.svc.Configured(ctx) {
		t.Fatal("a driver with no vault is not configured")
	}
	f.settings.set(config.KnowledgeConfig{})
	if f.svc.Configured(ctx) {
		t.Fatal("no driver is configured")
	}
	f.settings.set(obsidianAt(f.vault, ""))
	f.settings.mu.Lock()
	f.settings.err = errors.New("the database is gone")
	f.settings.mu.Unlock()
	if f.svc.Configured(ctx) {
		t.Fatal("an unreadable configuration is configured")
	}
}

// A page that is not there is named as it was asked for, so a refusal can
// say which.
func TestReadingAMissingPageNamesThePathAskedFor(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	_, err := f.svc.Read(context.Background(), "general/Nothing")
	if kerr := wantKnowledgeError(t, err, KnowledgePageNotFound); kerr.Path != "general/Nothing" || kerr.Version != "" {
		t.Fatalf("error %+v", kerr)
	}
}
