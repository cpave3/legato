package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/obsidiansync"
	"github.com/cpave3/legato/internal/engine/obsidiansync/obsidiansynctest"
	"github.com/cpave3/legato/internal/engine/obsidianvault"
	"github.com/cpave3/legato/internal/engine/store"
)

// desktopFixture is a home folder with the Obsidian desktop app's config
// folders a test writes, on a host named "here", whose live PIDs and
// running Flatpak apps the test sets: the supervisor's DesktopApps, never
// the real host's.
type desktopFixture struct {
	home    string
	mu      sync.Mutex
	alive   map[int]bool
	flatpak []string
	err     error
	nextPID int
}

func newDesktopFixture(t *testing.T) *desktopFixture {
	return &desktopFixture{home: t.TempDir(), alive: map[int]bool{}, nextPID: 4000}
}

func (d *desktopFixture) apps() ([]obsidianvault.DesktopApp, error) {
	d.mu.Lock()
	err := d.err
	d.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return obsidianvault.DesktopApps(obsidianvault.Env{
		Home: d.home, Hostname: "here",
		PIDAlive: func(pid int) bool { d.mu.Lock(); defer d.mu.Unlock(); return d.alive[pid] },
		FlatpakApps: func() ([]string, error) {
			d.mu.Lock()
			defer d.mu.Unlock()
			return append([]string(nil), d.flatpak...), nil
		},
	})
}

func (d *desktopFixture) configDir(install string) string {
	switch install {
	case obsidianvault.InstallFlatpak:
		return filepath.Join(d.home, ".var", "app", obsidianvault.FlatpakAppID, "config", "obsidian")
	case obsidianvault.InstallSnap:
		return filepath.Join(d.home, "snap", "obsidian", "current", ".config", "obsidian")
	}
	return filepath.Join(d.home, ".config", "obsidian")
}

// install writes an install's obsidian.json with these vaults, and runs it
// or not.
func (d *desktopFixture) install(t *testing.T, install string, running bool, vaults ...obsidianvault.KnownVault) {
	t.Helper()
	dir := d.configDir(install)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	doc := map[string]map[string]any{}
	for i, v := range vaults {
		entry := map[string]any{"path": v.Path, "ts": 1}
		if v.Open {
			entry["open"] = true
		}
		doc[strconv.Itoa(i)] = entry
	}
	b, err := json.Marshal(map[string]any{"vaults": doc})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "obsidian.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	d.run(t, install, running)
}

// run starts or quits an install: its SingletonLock, or Flatpak's list.
func (d *desktopFixture) run(t *testing.T, install string, running bool) {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	if install == obsidianvault.InstallFlatpak {
		d.flatpak = nil
		if running {
			d.flatpak = []string{obsidianvault.FlatpakAppID}
		}
		return
	}
	lock := filepath.Join(d.configDir(install), "SingletonLock")
	_ = os.Remove(lock)
	if !running {
		return
	}
	d.nextPID++
	d.alive[d.nextPID] = true
	if err := os.Symlink("here-"+strconv.Itoa(d.nextPID), lock); err != nil {
		t.Fatal(err)
	}
}

// forget removes an install's config folder: the app is gone.
func (d *desktopFixture) forget(t *testing.T, install string) {
	t.Helper()
	if err := os.RemoveAll(d.configDir(install)); err != nil {
		t.Fatal(err)
	}
}

func (d *desktopFixture) fail(err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.err = err
}

// syncLock makes dir's .obsidian/.sync.lock as ob does, touched at at.
func syncLock(t *testing.T, dir string, at time.Time) {
	t.Helper()
	lock := filepath.Join(dir, ".obsidian", ".sync.lock")
	if err := os.MkdirAll(lock, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(lock, at, at); err != nil {
		t.Fatal(err)
	}
}

// check fires the ticks up to the next 30-second check.
func (f *syncFixture) check(t *testing.T) { f.clock.ticks(t, 6) }

func (f *syncFixture) confirm(path string) {
	f.settings.mu.Lock()
	defer f.settings.mu.Unlock()
	f.settings.cfg.Obsidian.DesktopConfirmed = path
}

func (f *syncFixture) setVault(path string) {
	f.settings.mu.Lock()
	defer f.settings.mu.Unlock()
	f.settings.cfg.Obsidian.Vault = path
}

func wantDuplicate(t *testing.T, rec store.KnowledgeSyncRecord, kind, path string) {
	t.Helper()
	if rec.Duplicate == nil || rec.Duplicate.Kind != kind || rec.Duplicate.Path != path || rec.Duplicate.DetectedAt.IsZero() {
		t.Fatalf("duplicate %+v, want %s at %q (row %+v)", rec.Duplicate, kind, path, rec)
	}
}

func wantAlert(t *testing.T, f *syncFixture, title string) {
	t.Helper()
	items := knowledgeAlerts(t, NewKnowledgeSyncAttentionAdapter(f.db))
	if len(items) != 1 || items[0].Title != title || AttentionTierOf(items[0].SignalKind) != AttentionTierAlert {
		t.Fatalf("alerts %+v, want %q", items, title)
	}
}

func TestAFreshForeignSyncLockRefusesTheStartAndRaisesAnAlert(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	syncLock(t, f.vault, f.clock.Now().Add(knowledgeSyncLockWait))
	f.start(t)
	rec := f.waitFor(t, KnowledgeSyncAnotherSync)
	wantDuplicate(t, rec, "ob", f.vault)
	wantAlert(t, f, "Obsidian Sync: another sync owns this vault")
	if n := len(f.starts()); n != 0 {
		t.Fatalf("%d starts", n)
	}
}

// A vault that holds this one, with its own ob, is another sync too; the
// duplicate names the folder whose lock is fresh.
func TestAFreshLockInAFolderHoldingTheVaultRefusesTheStart(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	outer := t.TempDir()
	vault := filepath.Join(outer, "inner")
	if err := os.Mkdir(vault, 0o755); err != nil {
		t.Fatal(err)
	}
	f.setVault(vault)
	syncLock(t, outer, f.clock.Now().Add(knowledgeSyncLockWait))
	f.start(t)
	wantDuplicate(t, f.waitFor(t, KnowledgeSyncAnotherSync), "ob", outer)
}

func TestLegatosOwnFreshLockIsNeverAnotherSync(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	f.start(t)
	pid := f.waitFor(t, KnowledgeSyncRunning).PID
	syncEventually(t, "the fake's start", func() bool { return len(f.starts()) == 1 })
	// While its ob runs, the lock is its own.
	for range 6 {
		syncLock(t, f.vault, f.clock.Now())
		f.clock.tick(t)
	}
	if rec := f.row(t); rec.State != KnowledgeSyncRunning || rec.PID != pid {
		t.Fatalf("row %+v", rec)
	}
	// Its ob ends with the lock fresh; the restart 5 seconds on is within
	// the 6 its lock takes to go stale.
	syncLock(t, f.vault, f.clock.Now().Add(time.Second))
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	f.waitFor(t, KnowledgeSyncRestarting)
	f.clock.tick(t)
	syncEventually(t, "the restart", func() bool { return len(f.starts()) == 2 })
	f.waitFor(t, KnowledgeSyncRunning)
}

func TestARunningDesktopAppWithTheVaultOpenRefusesTheStart(t *testing.T) {
	cases := []struct {
		name    string
		install string
		path    func(vault string) string
		unres   bool
	}{
		{"native, the vault", obsidianvault.InstallNative, func(v string) string { return v }, false},
		{"flatpak, a vault holding it", obsidianvault.InstallFlatpak, filepath.Dir, false},
		{"snap, a vault inside it", obsidianvault.InstallSnap, func(v string) string { return filepath.Join(v, "sub") }, false},
		{"native, a vault it cannot resolve", obsidianvault.InstallNative, func(string) string { return "/run/user/1000/doc/abcd/vault" }, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newSyncFixture(t)
			t.Parallel()
			path := tc.path(f.vault)
			f.desktop.install(t, tc.install, true, obsidianvault.KnownVault{Path: path, Open: true})
			f.start(t)
			rec := f.waitFor(t, KnowledgeSyncAnotherSync)
			wantDuplicate(t, rec, tc.install, path)
			wantAlert(t, f, "Obsidian Sync: another sync owns this vault")
			if n := len(f.starts()); n != 0 {
				t.Fatalf("%d starts", n)
			}
		})
	}
}

// The 30-second check stops Legato's ob when the app opens the vault, and
// nothing restarts it when the app quits: only Try again does.
func TestTheAppOpeningTheVaultStopsObUntilTryAgain(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	f.desktop.install(t, obsidianvault.InstallNative, false)
	f.confirm(f.vault)
	f.start(t)
	pid := f.waitFor(t, KnowledgeSyncRunning).PID
	syncEventually(t, "the fake's start", func() bool { return len(f.starts()) == 1 })
	f.desktop.install(t, obsidianvault.InstallNative, true, obsidianvault.KnownVault{Path: f.vault, Open: true})
	f.check(t)
	rec := f.waitFor(t, KnowledgeSyncAnotherSync)
	wantDuplicate(t, rec, "native", f.vault)
	if rec.PID != 0 || obsidiansync.Alive(pid) {
		t.Fatalf("ob not stopped: %+v", rec)
	}

	f.desktop.run(t, obsidianvault.InstallNative, false)
	f.check(t)
	syncEventually(t, "the duplicate cleared", func() bool { return f.row(t).Duplicate == nil })
	if rec := f.row(t); rec.State != KnowledgeSyncAnotherSync || len(f.starts()) != 1 {
		t.Fatalf("restarted without Try again: %+v", rec)
	}

	f.retry(t)
	f.clock.tick(t)
	syncEventually(t, "the start Try again asked for", func() bool { return len(f.starts()) == 2 })
	if rec := f.waitFor(t, KnowledgeSyncRunning); rec.Duplicate != nil {
		t.Fatalf("row %+v", rec)
	}
}

// A Try again that finds the duplicate again records it afresh.
func TestTryAgainWithTheDuplicateStillThereRefusesAgain(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	f.desktop.install(t, obsidianvault.InstallSnap, true, obsidianvault.KnownVault{Path: f.vault, Open: true})
	f.start(t)
	first := f.waitFor(t, KnowledgeSyncAnotherSync).Duplicate.DetectedAt
	f.clock.ticks(t, 2)
	f.retry(t)
	f.clock.tick(t)
	syncEventually(t, "the retry consumed", func() bool { return f.row(t).RetryRequestedAt == nil })
	rec := f.row(t)
	wantDuplicate(t, rec, "snap", f.vault)
	if !rec.Duplicate.DetectedAt.After(first) || len(f.starts()) != 0 {
		t.Fatalf("row %+v, first %v", rec, first)
	}
}

func TestAKnownVaultWaitsForConfirmationThenStarts(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	f.desktop.install(t, obsidianvault.InstallNative, false, obsidianvault.KnownVault{Path: f.vault})
	f.start(t)
	rec := f.waitFor(t, KnowledgeSyncNeedsConfirmation)
	if rec.Duplicate != nil {
		t.Fatalf("row %+v", rec)
	}
	wantAlert(t, f, "Confirm Obsidian Sync on this machine")
	f.check(t)
	if n := len(f.starts()); n != 0 {
		t.Fatalf("%d starts before confirmation", n)
	}
	f.confirm(f.vault + "/")
	f.clock.tick(t)
	f.waitFor(t, KnowledgeSyncRunning)
	if items := knowledgeAlerts(t, NewKnowledgeSyncAttentionAdapter(f.db)); len(items) != 0 {
		t.Fatalf("alerts %+v", items)
	}
}

// The confirmation is a setting, so it survives a restart; it counts for
// the vault it names only.
func TestTheConfirmationSurvivesARestartAndIsAskedAgainForAnotherVault(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	parent := filepath.Dir(f.vault)
	f.desktop.install(t, obsidianvault.InstallNative, false, obsidianvault.KnownVault{Path: parent})
	f.confirm(f.vault)
	f.start(t)
	f.waitFor(t, KnowledgeSyncRunning)
	f.stop(t)
	f.start(t)
	f.waitFor(t, KnowledgeSyncRunning)

	other := t.TempDir()
	f.desktop.install(t, obsidianvault.InstallNative, false, obsidianvault.KnownVault{Path: parent}, obsidianvault.KnownVault{Path: other})
	f.setVault(other)
	f.clock.tick(t)
	f.waitFor(t, KnowledgeSyncNeedsConfirmation)
	if n := len(obsidiansynctest.Starts(other)); n != 0 {
		t.Fatalf("%d starts on the other vault", n)
	}
}

func TestAConfirmedVaultIsStillRefusedWhileTheAppRunsWithItOpen(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	f.desktop.install(t, obsidianvault.InstallFlatpak, true, obsidianvault.KnownVault{Path: f.vault, Open: true})
	f.confirm(f.vault)
	f.start(t)
	wantDuplicate(t, f.waitFor(t, KnowledgeSyncAnotherSync), "flatpak", f.vault)
}

// A known vault that appears while ob runs does not stop it, and raises no
// alert: the card asks.
func TestAKnownVaultAppearingWhileObRunsDoesNotStopIt(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	f.start(t)
	pid := f.waitFor(t, KnowledgeSyncRunning).PID
	f.desktop.install(t, obsidianvault.InstallNative, false, obsidianvault.KnownVault{Path: f.vault})
	f.check(t)
	if rec := f.row(t); rec.State != KnowledgeSyncRunning || rec.PID != pid {
		t.Fatalf("row %+v", rec)
	}
	if items := knowledgeAlerts(t, NewKnowledgeSyncAttentionAdapter(f.db)); len(items) != 0 {
		t.Fatalf("alerts %+v", items)
	}
}

// When no app knows the vault any more, the wait for confirmation ends by
// itself.
func TestNeedsConfirmationClearsWhenTheAppForgetsTheVault(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	f.desktop.install(t, obsidianvault.InstallSnap, false, obsidianvault.KnownVault{Path: f.vault})
	f.start(t)
	f.waitFor(t, KnowledgeSyncNeedsConfirmation)
	f.desktop.forget(t, obsidianvault.InstallSnap)
	f.check(t)
	f.waitFor(t, KnowledgeSyncRunning)
}

// An install whose vaults cannot be read: running, it refuses; not
// running, it asks, naming its config folder.
func TestAnInstallLegatoCannotReadCountsAsKnowingTheVault(t *testing.T) {
	for _, running := range []bool{true, false} {
		t.Run(strconv.FormatBool(running), func(t *testing.T) {
			f := newSyncFixture(t)
			t.Parallel()
			dir := f.desktop.configDir(obsidianvault.InstallNative)
			if err := os.MkdirAll(filepath.Join(dir, "obsidian.json"), 0o755); err != nil { // a folder: unreadable as JSON
				t.Fatal(err)
			}
			f.desktop.run(t, obsidianvault.InstallNative, running)
			f.start(t)
			if running {
				wantDuplicate(t, f.waitFor(t, KnowledgeSyncAnotherSync), "native", dir)
				return
			}
			f.waitFor(t, KnowledgeSyncNeedsConfirmation)
		})
	}
}

func TestAHostWhereTheAppCannotBeCheckedRefusesTheStart(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	f.desktop.fail(obsidianvault.ErrUnsupported)
	f.start(t)
	rec := f.waitFor(t, KnowledgeSyncAnotherSync)
	wantDuplicate(t, rec, "unsupported", "")
	if rec.Detail != "cannot check for the Obsidian app on this system" {
		t.Fatalf("detail %q", rec.Detail)
	}
}

// With the switch off nothing is checked and nothing raises an alert.
func TestTheSwitchOffClearsTheDuplicateAndChecksNothing(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	f.desktop.install(t, obsidianvault.InstallNative, true, obsidianvault.KnownVault{Path: f.vault, Open: true})
	f.start(t)
	f.waitFor(t, KnowledgeSyncAnotherSync)
	f.setSwitch(false)
	f.clock.tick(t)
	if rec := f.waitFor(t, KnowledgeSyncStopped); rec.Duplicate != nil {
		t.Fatalf("row %+v", rec)
	}
	f.check(t)
	if rec := f.row(t); rec.State != KnowledgeSyncStopped || rec.Duplicate != nil {
		t.Fatalf("row %+v", rec)
	}
	if items := knowledgeAlerts(t, NewKnowledgeSyncAttentionAdapter(f.db)); len(items) != 0 {
		t.Fatalf("alerts %+v", items)
	}
}
