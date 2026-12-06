package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
)

// writeOnDisk writes a page as Obsidian or Obsidian Sync would, outside
// Legato.
func writeOnDisk(t *testing.T, f *knowledgeFixture, rel, content string) string {
	t.Helper()
	path := filepath.Join(f.vault, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func mustScan(t *testing.T, f *knowledgeFixture) ScanStats {
	t.Helper()
	stats, err := f.svc.Scan(context.Background())
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	return stats
}

func spaced(paths []string) string { return strings.Join(paths, " ") }

func TestAScanFindsPagesAddedChangedAndRemovedOnDisk(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	path := writeOnDisk(t, f, "notes/Ideas.md", "alpha thoughts\n")
	mustScan(t, f)
	if got := spaced(searchPaths(t, f, SearchQuery{Query: "alpha"})); got != "notes/Ideas.md" {
		t.Fatalf("after adding: %q", got)
	}

	// Rewritten with the same size and an older modification time.
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	writeOnDisk(t, f, "notes/Ideas.md", "bravo thoughts\n")
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	mustScan(t, f)
	if got := spaced(searchPaths(t, f, SearchQuery{Query: "bravo"})); got != "notes/Ideas.md" {
		t.Fatalf("after changing: %q", got)
	}
	if got := searchPaths(t, f, SearchQuery{Query: "alpha"}); len(got) != 0 {
		t.Fatalf("the old body is still found: %v", got)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	mustScan(t, f)
	if got := searchPaths(t, f, SearchQuery{Query: "bravo"}); len(got) != 0 {
		t.Fatalf("after removing: %v", got)
	}
}

func TestReadingAPageChangedOnDiskGivesItAndIndexesItWithoutAScan(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	createPage(t, f, CreatePage{Title: "Deploys", Body: "charlie"})
	mustScan(t, f) // fresh: searches below do not scan
	path := filepath.Join(f.vault, "general", "Deploys.md")
	content := "---\ntags: [ops]\n---\n\ndelta and more\n"
	writeOnDisk(t, f, "general/Deploys.md", content)
	writeOnDisk(t, f, "general/Fresh.md", "echo\n")

	view, err := f.svc.Read(ctx, "general/deploys")
	if err != nil {
		t.Fatal(err)
	}
	if view.Body != "delta and more\n" || view.Version != versionOf([]byte(content)) {
		t.Fatalf("read %+v", view)
	}
	if got := spaced(searchPaths(t, f, SearchQuery{Query: "delta"})); got != "general/Deploys.md" {
		t.Fatalf("after the read, delta finds %q", got)
	}
	// A page with no row yet is indexed by its first read.
	if _, err := f.svc.Read(ctx, "general/Fresh.md"); err != nil {
		t.Fatal(err)
	}
	if got := spaced(searchPaths(t, f, SearchQuery{Query: "echo"})); got != "general/Fresh.md" {
		t.Fatalf("after the read, echo finds %q", got)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.Read(ctx, "general/Deploys")
	wantKnowledgeError(t, err, KnowledgePageNotFound)
	if got := searchPaths(t, f, SearchQuery{Query: "delta"}); len(got) != 0 {
		t.Fatalf("a gone page is still found: %v", got)
	}
}

// clockFixture gives the fixture a clock the test moves.
func clockFixture(t *testing.T, f *knowledgeFixture, opts KnowledgeOptions) *time.Time {
	t.Helper()
	now := knowledgeNow
	opts.DataDir, opts.InstanceID, opts.Now = f.dataDir, "inst-1", func() time.Time { return now }
	f.svc = NewKnowledgeService(f.db, f.settings, opts)
	return &now
}

func TestASearchScansFirstOnlyWhenTheLastScanIsStale(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	now := clockFixture(t, f, KnowledgeOptions{})
	mustScan(t, f)
	writeOnDisk(t, f, "inbox/Call.md", "foxtrot\n")

	*now = knowledgeNow.Add(5 * time.Second)
	if got := searchPaths(t, f, SearchQuery{Query: "foxtrot"}); len(got) != 0 {
		t.Fatalf("a fresh scan was repeated: %v", got)
	}
	*now = knowledgeNow.Add(11 * time.Second)
	if got := spaced(searchPaths(t, f, SearchQuery{Query: "foxtrot"})); got != "inbox/Call.md" {
		t.Fatalf("a stale scan was not repeated: %q", got)
	}
}

// slowDriver is the Obsidian driver with reads that take a while, counting
// its scans.
type slowDriver struct {
	KnowledgeDriver
	delay  time.Duration
	scans  *atomic.Int32
	onRead func(path string)
}

func (d slowDriver) Scan(known map[string]string) (KnowledgeScan, error) {
	d.scans.Add(1)
	return d.KnowledgeDriver.Scan(known)
}

func (d slowDriver) Read(path string) (KnowledgeFile, error) {
	time.Sleep(d.delay)
	file, err := d.KnowledgeDriver.Read(path)
	if d.onRead != nil {
		d.onRead(path)
	}
	return file, err
}

func TestASearchWhoseScanRunsOutOfTimeAnswersFromTheIndex(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	scans := &atomic.Int32{}
	now := clockFixture(t, f, KnowledgeOptions{Driver: func(vault, folder string) KnowledgeDriver {
		return slowDriver{KnowledgeDriver: newObsidianDriver(vault, folder), delay: 300 * time.Millisecond, scans: scans}
	}})
	f.svc.preScanDeadline = 700 * time.Millisecond
	names := []string{"a", "b", "c", "d", "e", "f"}
	for _, name := range names {
		writeOnDisk(t, f, "golf/"+name+".md", "golf\n")
	}
	start := time.Now()
	results, err := f.svc.Search(context.Background(), SearchQuery{Query: "golf"})
	if err != nil {
		t.Fatalf("a search cut off is an error: %v", err)
	}
	if took := time.Since(start); took > 1600*time.Millisecond {
		t.Fatalf("the search took %v", took)
	}
	if len(results) == 0 || len(results) == len(names) {
		t.Fatalf("found %d pages; want those indexed before the deadline", len(results))
	}
	// Another search soon after answers from the index without scanning.
	*now = knowledgeNow.Add(5 * time.Second)
	if _, err := f.svc.Search(context.Background(), SearchQuery{Query: "golf"}); err != nil {
		t.Fatal(err)
	}
	if got := scans.Load(); got != 1 {
		t.Fatalf("%d scans", got)
	}
}

func TestAScanDoesNotOverwriteARowAWriteRefreshedMeanwhile(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	var edited atomic.Bool
	var svc *KnowledgeService
	svc = NewKnowledgeService(f.db, f.settings, KnowledgeOptions{
		DataDir: f.dataDir, InstanceID: "inst-1", Now: func() time.Time { return knowledgeNow },
		Driver: func(vault, folder string) KnowledgeDriver {
			return slowDriver{KnowledgeDriver: newObsidianDriver(vault, folder), scans: &atomic.Int32{}, onRead: func(string) {
				// Legato edits the page after the scan read it and before
				// the scan indexes what it read.
				if edited.CompareAndSwap(false, true) {
					disk := mustRead(t, filepath.Join(f.vault, "general", "Plan.md"))
					if _, err := svc.Edit(ctx, agentActor, EditPage{Path: "general/Plan.md", Version: versionOf([]byte(disk)), Body: "india\n"}); err != nil {
						t.Error(err)
					}
				}
			}}
		},
	})
	f.svc = svc
	createPage(t, f, CreatePage{Title: "Plan", Body: "x"})
	writeOnDisk(t, f, "general/Plan.md", "hotel\n")
	edited.Store(false)
	mustScan(t, f)
	if got := spaced(searchPaths(t, f, SearchQuery{Query: "india"})); got != "general/Plan.md" {
		t.Fatalf("the write's row was overwritten: india finds %q", got)
	}
	if got := searchPaths(t, f, SearchQuery{Query: "hotel"}); len(got) != 0 {
		t.Fatalf("the scan's stale read was indexed: %v", got)
	}
}

func TestAMissingRootKeepsEveryRowUntilItComesBack(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	createPage(t, f, CreatePage{Title: "Kept", Body: "juliet"})
	mustScan(t, f)
	key := f.svc.RootKey(ctx)
	away := f.vault + "-away"
	if err := os.Rename(f.vault, away); err != nil {
		t.Fatal(err)
	}
	_, err := f.svc.Scan(ctx)
	wantKnowledgeError(t, err, KnowledgeUnavailable)
	rec, err := f.db.KnowledgeScanByRoot(ctx, key)
	if err != nil || rec.UnavailableSince == nil || rec.Error == "" {
		t.Fatalf("record %+v, %v", rec, err)
	}
	if keys, _ := f.db.KnowledgePageKeys(ctx, key); len(keys) != 1 {
		t.Fatalf("rows %+v", keys)
	}
	if err := os.Rename(away, f.vault); err != nil {
		t.Fatal(err)
	}
	if stats := mustScan(t, f); stats.Pages != 1 {
		t.Fatalf("stats %+v", stats)
	}
	if rec, _ := f.db.KnowledgeScanByRoot(ctx, key); rec.UnavailableSince != nil || rec.Error != "" {
		t.Fatalf("record after %+v", rec)
	}
}

func TestDotFoldersLinksAndLargePagesAreNeverIndexed(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	writeOnDisk(t, f, "Real.md", "kilo\n")
	writeOnDisk(t, f, "Grows.md", "kilo\n")
	mustScan(t, f)
	writeOnDisk(t, f, ".obsidian/Hidden.md", "kilo\n")
	writeOnDisk(t, f, "notes/.trash/Old.md", "kilo\n")
	if err := os.Symlink(filepath.Join(f.vault, "Real.md"), filepath.Join(f.vault, "Link.md")); err != nil {
		t.Fatal(err)
	}
	big := "kilo " + strings.Repeat("x", 1<<20) + "\n"
	writeOnDisk(t, f, "Big.md", big)
	writeOnDisk(t, f, "Grows.md", big)
	mustScan(t, f)
	keys, err := f.db.KnowledgePageKeys(ctx, f.svc.RootKey(ctx))
	if err != nil || len(keys) != 1 || keys[0].Path != "Real.md" {
		t.Fatalf("indexed %+v, %v", keys, err)
	}
}

func TestAConflictedCopyIsIndexedFlaggedAndCounted(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	writeOnDisk(t, f, "Notes/Plan.md", "lima\n")
	writeOnDisk(t, f, "Notes/Plan (Conflicted copy laptop 202612051403).md", "lima\n")
	writeOnDisk(t, f, "Top (Conflicted copy my phone 202612051403).md", "lima\n")
	stats := mustScan(t, f)
	if stats.Pages != 3 || stats.Conflicted != 2 {
		t.Fatalf("stats %+v", stats)
	}
	results, err := f.svc.Search(ctx, SearchQuery{Query: "lima"})
	if err != nil {
		t.Fatal(err)
	}
	flagged := map[string]bool{}
	for _, r := range results {
		flagged[r.Path] = r.Conflicted
	}
	if len(flagged) != 3 || flagged["Notes/Plan.md"] || !flagged["Notes/Plan (Conflicted copy laptop 202612051403).md"] || !flagged["Top (Conflicted copy my phone 202612051403).md"] {
		t.Fatalf("flagged %v", flagged)
	}
	root := f.svc.RootKey(ctx)
	for path, want := range map[string]string{
		"notes/plan (conflicted copy laptop 202612051403).md": "Notes/Plan.md",
		"top (conflicted copy my phone 202612051403).md":      "Top.md",
	} {
		page, err := f.db.KnowledgePageByKey(ctx, root, path)
		if err != nil || page.ConflictOf.String != want {
			t.Fatalf("%s: conflict_of %+v, %v", path, page.ConflictOf, err)
		}
	}
	if rec, _ := f.db.KnowledgeScanByRoot(ctx, root); rec.Conflicted != 2 {
		t.Fatalf("record %+v", rec)
	}
}

func TestChangingTheFolderSwapsThePagesFoundAndKeepsWriteRecords(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	f.settings.set(obsidianAt(f.vault, "A"))
	if err := os.Mkdir(filepath.Join(f.vault, "A"), 0o755); err != nil {
		t.Fatal(err)
	}
	createPage(t, f, CreatePage{Title: "Old", Body: "mike"})
	writeOnDisk(t, f, "B/New.md", "mike\n")
	mustScan(t, f)

	// A folder that does not exist yet is missing, not a new root.
	f.settings.set(obsidianAt(f.vault, "C"))
	_, err := f.svc.Scan(ctx)
	wantKnowledgeError(t, err, KnowledgeUnavailable)
	f.settings.set(obsidianAt(f.vault, "A"))
	if got := spaced(searchPaths(t, f, SearchQuery{Query: "mike"})); got != "general/Old.md" {
		t.Fatalf("the old root lost its pages: %q", got)
	}

	f.settings.set(obsidianAt(f.vault, "B"))
	mustScan(t, f)
	if got := spaced(searchPaths(t, f, SearchQuery{Query: "mike"})); got != "New.md" {
		t.Fatalf("after the change: %q", got)
	}
	var writes int
	if err := f.db.DB().GetContext(ctx, &writes, `SELECT COUNT(*) FROM knowledge_writes`); err != nil || writes != 1 {
		t.Fatalf("write records %d, %v", writes, err)
	}
}

func TestScanningWithNoKnowledgeBaseOrNoVaultTouchesNothing(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	createPage(t, f, CreatePage{Title: "Kept", Body: "x"})
	root := f.svc.RootKey(ctx)
	f.settings.set(config.KnowledgeConfig{})
	_, err := f.svc.Scan(ctx)
	wantKnowledgeError(t, err, KnowledgeOff)
	f.settings.set(config.KnowledgeConfig{Driver: "obsidian"})
	_, err = f.svc.Scan(ctx)
	wantKnowledgeError(t, err, KnowledgeUnavailable)
	if keys, _ := f.db.KnowledgePageKeys(ctx, root); len(keys) != 1 {
		t.Fatalf("rows %+v", keys)
	}
}

// healthDriver is the Obsidian driver reporting the health it is given,
// and failing reads as the root gone when told to.
type healthDriver struct {
	KnowledgeDriver
	state     string
	readsGone bool
}

func (d healthDriver) Health() KnowledgeDriverHealth {
	h := d.KnowledgeDriver.Health()
	if d.state != "" {
		h.State = d.state
	}
	return h
}

func (d healthDriver) Read(path string) (KnowledgeFile, error) {
	if d.readsGone {
		return KnowledgeFile{}, &KnowledgeError{Code: KnowledgeUnavailable, Message: "the root went away"}
	}
	return d.KnowledgeDriver.Read(path)
}

// A root Legato can read but not write is still scanned, so pages Obsidian
// Sync brings in reach search; only a missing or unreadable root is not.
func TestARootThatCannotBeWrittenIsStillScanned(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	clockFixture(t, f, KnowledgeOptions{Driver: func(vault, folder string) KnowledgeDriver {
		return healthDriver{KnowledgeDriver: newObsidianDriver(vault, folder), state: "not_writable"}
	}})
	writeOnDisk(t, f, "inbox/Synced.md", "kilo\n")
	if stats := mustScan(t, f); stats.New != 1 {
		t.Fatalf("stats %+v", stats)
	}
	rec, err := f.db.KnowledgeScanByRoot(ctx, f.svc.RootKey(ctx))
	if err != nil || rec.UnavailableSince != nil || rec.LastScanAt == nil {
		t.Fatalf("record %+v, %v", rec, err)
	}
}

// A root lost while a scan reads its pages is recorded as unavailable, as
// one lost before the scan is.
func TestARootLostDuringAScanIsRecorded(t *testing.T) {
	t.Parallel()
	f := newKnowledgeFixture(t)
	ctx := context.Background()
	clockFixture(t, f, KnowledgeOptions{Driver: func(vault, folder string) KnowledgeDriver {
		return healthDriver{KnowledgeDriver: newObsidianDriver(vault, folder), readsGone: true}
	}})
	writeOnDisk(t, f, "inbox/Lost.md", "lima\n")
	_, err := f.svc.Scan(ctx)
	wantKnowledgeError(t, err, KnowledgeUnavailable)
	rec, err := f.db.KnowledgeScanByRoot(ctx, f.svc.RootKey(ctx))
	if err != nil || rec.UnavailableSince == nil || rec.Error != "the root went away" {
		t.Fatalf("record %+v, %v", rec, err)
	}
}
