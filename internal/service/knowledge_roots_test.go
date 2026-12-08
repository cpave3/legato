package service

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
)

// A trial's knowledge root (LEG-926): a folder of Legato's own, under the
// data folder, that calls bound to it read, search, write and scan instead
// of the operator's vault.
func trialRoot(t *testing.T, f *knowledgeFixture, trial string) (string, context.Context) {
	t.Helper()
	dir := filepath.Join(f.dataDir, "eval-knowledge", trial)
	if _, err := f.svc.AddTrialRoot(context.Background(), trial, dir); err != nil {
		t.Fatalf("add the trial root: %v", err)
	}
	return dir, WithKnowledgeRoot(context.Background(), dir)
}

func writeAt(t *testing.T, dir, rel, content string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func searchIn(t *testing.T, ctx context.Context, svc *KnowledgeService, query string) string {
	t.Helper()
	results, err := svc.Search(ctx, SearchQuery{Query: query})
	if err != nil {
		t.Fatalf("search %q: %v", query, err)
	}
	paths := []string{}
	for _, r := range results {
		paths = append(paths, r.Path)
	}
	return spaced(paths)
}

func TestAScanOfTheOperatorsVaultKeepsATrialRootsRowsAndTheReverse(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	dir, trial := trialRoot(t, f, "et-1")
	writeOnDisk(t, f, "Ops.md", "alpha in the vault\n")
	writeAt(t, dir, "Seeded.md", "alpha in the trial\n")

	for range 2 {
		if _, err := f.svc.Scan(ctx); err != nil {
			t.Fatalf("scan the vault: %v", err)
		}
		if _, err := f.svc.Scan(trial); err != nil {
			t.Fatalf("scan the trial root: %v", err)
		}
		if got := searchIn(t, ctx, f.svc, "alpha"); got != "Ops.md" {
			t.Fatalf("the vault's search finds %q", got)
		}
		if got := searchIn(t, trial, f.svc, "alpha"); got != "Seeded.md" {
			t.Fatalf("the trial's search finds %q", got)
		}
	}

	// A write bound to the trial lands in its root, never in the vault.
	written, err := f.svc.Create(trial, agentActor, CreatePage{Title: "Findings", Body: "bravo"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(written.Path))); err != nil {
		t.Fatalf("the trial's page is not in its root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.vault, filepath.FromSlash(written.Path))); !os.IsNotExist(err) {
		t.Fatalf("the trial's page reached the vault: %v", err)
	}
	if got := searchIn(t, ctx, f.svc, "bravo"); got != "" {
		t.Fatalf("the vault's search finds the trial's page: %q", got)
	}
	if view, err := f.svc.Read(trial, "Seeded"); err != nil || view.Body != "alpha in the trial\n" {
		t.Fatalf("read in the trial: %+v, %v", view, err)
	}
	if _, err := f.svc.Read(ctx, "Seeded"); err == nil {
		t.Fatal("the vault reads the trial's page")
	}
}

func TestATrialRootIsUsableWhateverTheOperatorConfigured(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	dir, trial := trialRoot(t, f, "et-1")
	f.settings.set(config.KnowledgeConfig{})
	if !f.svc.Configured(trial) {
		t.Fatal("a trial root is not configured while the operator has no knowledge base")
	}
	h := f.svc.Health(trial)
	if h.State != "ok" || h.Root != resolveExisting(dir) || !h.Configured {
		t.Fatalf("health %+v", h)
	}
	if got := f.svc.RootKey(trial); got != resolveExisting(dir) {
		t.Fatalf("root key %q", got)
	}
	if f.svc.Configured(context.Background()) {
		t.Fatal("the operator's knowledge base is configured")
	}
}

func TestARootNoTrialAddedOrOneRemovedIsUnavailable(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	stray := WithKnowledgeRoot(ctx, t.TempDir())
	_, err := f.svc.Create(stray, agentActor, CreatePage{Title: "Nope", Body: "x"})
	wantKnowledgeError(t, err, KnowledgeUnavailable)

	dir, trial := trialRoot(t, f, "et-1")
	writeAt(t, dir, "Seeded.md", "charlie\n")
	if _, err := f.svc.Scan(trial); err != nil {
		t.Fatal(err)
	}
	writeOnDisk(t, f, "Ops.md", "charlie\n")
	if _, err := f.svc.Scan(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.RemoveTrialRoot(ctx, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the trial's folder stays: %v", err)
	}
	keys, err := f.db.KnowledgePageKeys(ctx, resolveExisting(dir))
	if err != nil || len(keys) != 0 {
		t.Fatalf("the trial's rows stay: %v, %v", keys, err)
	}
	_, err = f.svc.Search(trial, SearchQuery{Query: "charlie"})
	wantKnowledgeError(t, err, KnowledgeUnavailable)
	if got := searchIn(t, ctx, f.svc, "charlie"); got != "Ops.md" {
		t.Fatalf("the vault lost its page: %q", got)
	}
}

func TestScansOfTwoRootsNeverWaitOnOneLock(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	reading := make(chan struct{}, 1)
	slow := func(vault, folder string) KnowledgeDriver {
		if vault != f.vault {
			return newObsidianDriver(vault, folder)
		}
		return slowDriver{KnowledgeDriver: newObsidianDriver(vault, folder), delay: 400 * time.Millisecond, scans: &atomic.Int32{},
			onRead: func(string) {
				select {
				case reading <- struct{}{}:
				default:
				}
			}}
	}
	clockFixture(t, f, KnowledgeOptions{Driver: slow})
	dir, trial := trialRoot(t, f, "et-1")
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		writeOnDisk(t, f, name+".md", "delta\n")
	}
	writeAt(t, dir, "Seeded.md", "delta\n")

	done := make(chan error, 1)
	go func() {
		_, err := f.svc.Scan(context.Background())
		done <- err
	}()
	<-reading
	start := time.Now()
	if _, err := f.svc.Scan(trial); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 300*time.Millisecond {
		t.Fatalf("the trial's scan waited %v for the vault's", took)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestAVaultSearchCutOffNeverCutsOffATrialsPreScan(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	slow := func(vault, folder string) KnowledgeDriver {
		if vault != f.vault {
			return newObsidianDriver(vault, folder)
		}
		return slowDriver{KnowledgeDriver: newObsidianDriver(vault, folder), delay: 300 * time.Millisecond, scans: &atomic.Int32{}}
	}
	clockFixture(t, f, KnowledgeOptions{Driver: slow})
	f.svc.preScanDeadline = 400 * time.Millisecond
	dir, trial := trialRoot(t, f, "et-1")
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		writeOnDisk(t, f, name+".md", "echo\n")
	}
	writeAt(t, dir, "Seeded.md", "echo\n")
	if _, err := f.svc.Search(context.Background(), SearchQuery{Query: "echo"}); err != nil {
		t.Fatal(err)
	}
	// The vault's scan was cut off; the trial's root was never scanned, so
	// its search scans it first and finds its page.
	if got := searchIn(t, trial, f.svc, "echo"); got != "Seeded.md" {
		t.Fatalf("the trial's search finds %q", got)
	}
}
