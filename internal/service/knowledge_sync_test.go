package service

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/obsidiansync"
	"github.com/cpave3/legato/internal/engine/obsidiansync/obsidiansynctest"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// syncClock is the supervisor's clock: it moves only when a test fires a
// waiter, so its 5-second ticks, backoff and timeouts run at once.
type syncClock struct {
	mu      sync.Mutex
	now     time.Time
	seq     int
	waiters []syncWaiter
}

type syncWaiter struct {
	seq int
	d   time.Duration
	at  time.Time
	ch  chan time.Time
}

func newSyncClock() *syncClock {
	return &syncClock{now: time.Date(2026, 12, 7, 4, 0, 0, 0, time.UTC)}
}

func (c *syncClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *syncClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq++
	ch := make(chan time.Time, 1)
	c.waiters = append(c.waiters, syncWaiter{seq: c.seq, d: d, at: c.now.Add(d), ch: ch})
	return ch
}

// fire waits for a waiter of d, moves the clock to it and fires it (and
// any due before it), then waits until the supervisor waits again: its
// next tick, or a stop's grace.
func (c *syncClock) fire(t *testing.T, d time.Duration) {
	t.Helper()
	var fired int
	syncEventually(t, "a wait of "+d.String(), func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		i := slices.IndexFunc(c.waiters, func(w syncWaiter) bool { return w.d == d })
		if i < 0 {
			return false
		}
		c.now, fired = c.waiters[i].at, c.seq
		kept := c.waiters[:0]
		for _, w := range c.waiters {
			if w.at.After(c.now) {
				kept = append(kept, w)
				continue
			}
			w.ch <- c.now
		}
		c.waiters = kept
		return true
	})
	syncEventually(t, "the supervisor to wait again", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.seq > fired
	})
}

// tick fires the supervisor's next 5-second tick.
func (c *syncClock) tick(t *testing.T) { c.fire(t, KnowledgeSyncTick) }

func (c *syncClock) ticks(t *testing.T, n int) {
	for range n {
		c.tick(t)
	}
}

func syncEventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

type syncFixture struct {
	db       *store.Store
	store    KnowledgeSyncStore
	vault    string
	settings *knowledgeSettings
	clock    *syncClock
	sync     *KnowledgeSync
	cancel   context.CancelFunc
	done     chan struct{}
	command  func() (string, error)
	cmdline  func(int) (obsidiansync.CommandLine, error)
	desktop  *desktopFixture
}

// newSyncFixture is a supervisor over an empty vault with the switch on,
// whose ob is the fake: this test binary.
func newSyncFixture(t *testing.T) *syncFixture {
	t.Helper()
	vault := t.TempDir()
	return &syncFixture{
		db: storetest.New(t), vault: vault, clock: newSyncClock(),
		settings: &knowledgeSettings{cfg: config.KnowledgeConfig{Obsidian: config.KnowledgeObsidianConfig{Vault: vault, RunSync: true}}},
		command:  func() (string, error) { return os.Args[0], nil },
		desktop:  newDesktopFixture(t),
	}
}

// start runs the supervisor until the test ends, as the holder of the lock.
func (f *syncFixture) start(t *testing.T) {
	t.Helper()
	st := f.store
	if st == nil {
		st = f.db
	}
	f.sync = NewKnowledgeSync(KnowledgeSyncOptions{
		Store: st, Settings: f.settings, Command: f.command, Now: f.clock.Now, After: f.clock.After,
		CommandLine: f.cmdline, DesktopApps: f.desktop.apps, Logf: t.Logf,
	})
	ctx, cancel := context.WithCancel(context.Background())
	f.cancel, f.done = cancel, make(chan struct{})
	go func() { defer close(f.done); f.sync.Run(ctx) }()
	t.Cleanup(func() { f.stop(t) })
	// Taking the lock waits for a lock of Legato's own to go stale first.
	f.clock.fire(t, knowledgeSyncLockWait)
}

// stop ends the supervisor, firing any stop's grace, as Legato's shutdown.
func (f *syncFixture) stop(t *testing.T) {
	f.cancel()
	for {
		select {
		case <-f.done:
			return
		case <-time.After(20 * time.Millisecond):
			f.clock.mu.Lock()
			for _, w := range f.clock.waiters {
				w.ch <- w.at
			}
			f.clock.waiters = nil
			f.clock.mu.Unlock()
		}
	}
}

func (f *syncFixture) row(t *testing.T) store.KnowledgeSyncRecord {
	t.Helper()
	rec, err := f.db.KnowledgeSync(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

// waitFor waits until the row is in a state, and returns it.
func (f *syncFixture) waitFor(t *testing.T, state string) store.KnowledgeSyncRecord {
	t.Helper()
	var rec store.KnowledgeSyncRecord
	syncEventually(t, "state "+state, func() bool { rec = f.row(t); return rec.State == state })
	return rec
}

func (f *syncFixture) script(t *testing.T, lines ...string) {
	t.Helper()
	if err := obsidiansynctest.Script(f.vault, lines...); err != nil {
		t.Fatal(err)
	}
}

func (f *syncFixture) say(t *testing.T, n int, line string) {
	t.Helper()
	if err := obsidiansynctest.Say(f.vault, n, line); err != nil {
		t.Fatal(err)
	}
}

func (f *syncFixture) setSwitch(on bool) {
	f.settings.mu.Lock()
	defer f.settings.mu.Unlock()
	f.settings.cfg.Obsidian.RunSync = on
}

// retry asks for Try again a moment after the clock, so after the state's
// since.
func (f *syncFixture) retry(t *testing.T) {
	t.Helper()
	if err := f.db.RequestKnowledgeSyncRetry(context.Background(), f.clock.Now().Add(time.Millisecond)); err != nil {
		t.Fatal(err)
	}
}

func (f *syncFixture) starts() []obsidiansynctest.Start { return obsidiansynctest.Starts(f.vault) }

func TestObIsStartedWithTheVaultAsTypedAndItsPIDRecorded(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	f.start(t)
	rec := f.waitFor(t, KnowledgeSyncRunning)
	var starts []obsidiansynctest.Start
	syncEventually(t, "a start", func() bool { starts = f.starts(); return len(starts) == 1 })
	if !slices.Equal(starts[0].Args, []string{"sync", "--continuous", "--path", f.vault}) || rec.PID != starts[0].PID {
		t.Fatalf("start %+v, row %+v", starts[0], rec)
	}
}

func TestFullySyncedGivesSyncedAndNinetySecondsWithoutOneGivesRunning(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	f.script(t, "say Fully synced")
	f.start(t)
	rec := f.waitFor(t, KnowledgeSyncSynced)
	if rec.LastSyncedAt == nil || !rec.LastSyncedAt.Equal(f.clock.Now()) {
		t.Fatalf("last_synced_at = %v", rec.LastSyncedAt)
	}
	since := *rec.Since
	f.clock.ticks(t, 18) // 90 seconds: still within
	if rec := f.row(t); rec.State != KnowledgeSyncSynced {
		t.Fatalf("after 90s: %+v", rec)
	}
	f.clock.tick(t)
	rec = f.waitFor(t, KnowledgeSyncRunning)
	if !rec.Since.Equal(since) {
		t.Fatalf("since moved from %v to %v between synced and running", since, rec.Since)
	}
}

func TestExitsTwoAndThreeWaitForTryAgain(t *testing.T) {
	for _, tc := range []struct {
		code, state, detail, alert string
	}{
		{"2", KnowledgeSyncNotLoggedIn, "run ob login on this host", "Obsidian Sync: not logged in"},
		{"3", KnowledgeSyncNotSetUp, "run ob sync-setup --path <vault> on this host", "Obsidian Sync: not set up for this vault"},
	} {
		t.Run(tc.state, func(t *testing.T) {
			f := newSyncFixture(t)
			t.Parallel()
			f.script(t, "exit "+tc.code)
			f.start(t)
			rec := f.waitFor(t, tc.state)
			if want := strings.ReplaceAll(tc.detail, "<vault>", f.vault); rec.Detail != want || rec.PID != 0 {
				t.Fatalf("row %+v, want detail %q", rec, want)
			}
			if items := knowledgeAlerts(t, NewKnowledgeSyncAttentionAdapter(f.db)); len(items) != 1 || items[0].Title != tc.alert || items[0].Detail != rec.Detail {
				t.Fatalf("items %+v", items)
			}
			f.clock.ticks(t, 3)
			if n := len(f.starts()); n != 1 {
				t.Fatalf("%d starts before Try again", n)
			}
			f.retry(t)
			f.clock.tick(t)
			syncEventually(t, "the start Try again asked for", func() bool { return len(f.starts()) == 2 })
			syncEventually(t, "the retry consumed", func() bool {
				rec := f.row(t)
				return rec.State == tc.state && rec.RetryRequestedAt == nil
			})
		})
	}
}

func TestAnotherSyncInstanceWaitsForTryAgain(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	f.script(t, "err Another sync instance is already running for this vault.", "exit 1")
	f.start(t)
	f.waitFor(t, KnowledgeSyncAnotherSync)
	if items := knowledgeAlerts(t, NewKnowledgeSyncAttentionAdapter(f.db)); len(items) != 1 || items[0].Title != "Obsidian Sync: another sync owns this vault" {
		t.Fatalf("items %+v", items)
	}
	f.clock.ticks(t, 2)
	if n := len(f.starts()); n != 1 {
		t.Fatalf("%d starts", n)
	}
}

func TestACrashRestartsAfterFiveSecondsThenTen(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	f.script(t, "exit 1")
	f.start(t)
	rec := f.waitFor(t, KnowledgeSyncRestarting)
	if rec.Detail != "ob exited (exit code 1); trying again in 5s" || rec.PID != 0 {
		t.Fatalf("row %+v", rec)
	}
	f.clock.tick(t) // 5s
	syncEventually(t, "the second start", func() bool { return len(f.starts()) == 2 })
	syncEventually(t, "a wait of 10s", func() bool { return strings.HasSuffix(f.row(t).Detail, "trying again in 10s") })
	f.clock.tick(t) // 5s of the 10
	if n := len(f.starts()); n != 2 {
		t.Fatalf("%d starts 5s into a 10s wait", n)
	}
	f.clock.tick(t)
	syncEventually(t, "the third start", func() bool { return len(f.starts()) == 3 })
}

func TestTryAgainSkipsTheRestOfTheWaitToRestart(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	f.script(t, "exit 1")
	f.start(t)
	f.waitFor(t, KnowledgeSyncRestarting)
	f.clock.tick(t)
	syncEventually(t, "a wait of 10s", func() bool { return strings.HasSuffix(f.row(t).Detail, "trying again in 10s") })
	f.retry(t)
	f.clock.tick(t)
	syncEventually(t, "the start Try again asked for", func() bool { return len(f.starts()) == 3 })
}

// A healthy ob is never restarted by a Try again.
func TestTryAgainWhileObRunsIsClearedAndIgnored(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	f.start(t)
	f.waitFor(t, KnowledgeSyncRunning)
	syncEventually(t, "the start", func() bool { return len(f.starts()) == 1 })
	f.retry(t)
	f.clock.tick(t)
	syncEventually(t, "the retry cleared", func() bool { return f.row(t).RetryRequestedAt == nil })
	if n := len(f.starts()); n != 1 {
		t.Fatalf("%d starts", n)
	}
}

func TestFiveMinutesOfFailedSignInStopObAndRaiseAnAlertUntilTryAgain(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	f.script(t, "err Failed to authenticate")
	f.start(t)
	attention := NewKnowledgeSyncAttentionAdapter(f.db)
	rec := f.waitFor(t, KnowledgeSyncAuthFailing)
	if rec.PID == 0 || rec.AuthFailingSince == nil {
		t.Fatalf("row %+v", rec)
	}
	if items := knowledgeAlerts(t, attention); len(items) != 0 {
		t.Fatalf("an alert before the stop: %+v", items)
	}
	f.clock.ticks(t, 59)
	if rec := f.row(t); rec.PID == 0 {
		t.Fatalf("stopped before 5 minutes: %+v", rec)
	}
	f.clock.tick(t)
	syncEventually(t, "ob stopped", func() bool { return f.row(t).PID == 0 })
	rec = f.waitFor(t, KnowledgeSyncAuthFailing)
	if rec.Detail != "stopped after 5 minutes of failed sign-in" || !rec.Since.Equal(f.clock.Now()) {
		t.Fatalf("row %+v", rec)
	}
	items := knowledgeAlerts(t, attention)
	if len(items) != 1 || items[0].Title != "Obsidian Sync: sign-in failing" || items[0].SourceRevision != rec.Since.Format(time.RFC3339Nano) {
		t.Fatalf("items %+v", items)
	}
	if action, ok := PrimaryAction(items[0].Actions); !ok || action.Label != "Open Settings › Knowledge" || items[0].Navigation != (AttentionNavigation{Kind: "settings", Target: "knowledge"}) {
		t.Fatalf("the alert opens %+v with %+v", items[0].Navigation, items[0].Actions)
	}
	if tier := AttentionTierOf(items[0].SignalKind); tier != AttentionTierAlert {
		t.Fatalf("tier %s", tier)
	}
	f.clock.ticks(t, 2)
	if n := len(f.starts()); n != 1 {
		t.Fatalf("%d starts after the stop", n)
	}

	f.script(t)
	f.retry(t)
	f.clock.tick(t)
	syncEventually(t, "the start Try again asked for", func() bool { return len(f.starts()) == 2 })
	rec = f.waitFor(t, KnowledgeSyncRunning)
	if rec.AuthFailingSince != nil {
		t.Fatalf("the sign-in clock was kept: %+v", rec)
	}
	f.say(t, 2, "Fully synced")
	f.waitFor(t, KnowledgeSyncSynced)
	if items := knowledgeAlerts(t, attention); len(items) != 0 {
		t.Fatalf("the alert stayed: %+v", items)
	}
}

// The sign-in clock carries over a restart, and runs out while ob waits to
// start again.
func TestTheSignInClockRunsOutWhileObWaitsToRestart(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	f.script(t, "err Failed to authenticate", "exit 1")
	f.start(t)
	f.waitFor(t, KnowledgeSyncRestarting)
	// Each start fails to sign in and exits; the waits grow to 5 minutes.
	for rec := f.row(t); rec.State != KnowledgeSyncAuthFailing || rec.PID != 0; rec = f.row(t) {
		f.clock.tick(t)
		if f.clock.Now().Sub(newSyncClock().now) > 6*time.Minute {
			t.Fatalf("no stop after 6 minutes: %+v", f.row(t))
		}
	}
	rec := f.row(t)
	if rec.Detail != "stopped after 5 minutes of failed sign-in" || rec.AuthFailingSince == nil {
		t.Fatalf("row %+v", rec)
	}
	n := len(f.starts())
	f.clock.ticks(t, 70)
	if len(f.starts()) != n {
		t.Fatal("ob was restarted after the sign-in stop")
	}
}

func TestTurningTheSwitchOffStopsObAtTheNextTick(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	f.start(t)
	pid := f.waitFor(t, KnowledgeSyncRunning).PID
	f.setSwitch(false)
	f.clock.tick(t)
	rec := f.waitFor(t, KnowledgeSyncStopped)
	if rec.PID != 0 || rec.Detail != "turned off in Settings" || obsidiansync.Alive(pid) {
		t.Fatalf("row %+v, ob alive %v", rec, obsidiansync.Alive(pid))
	}
	f.setSwitch(true)
	f.clock.tick(t)
	f.waitFor(t, KnowledgeSyncRunning)
}

// Off and on again starts afresh: the sign-in clock with it.
func TestTurningTheSwitchOffAndOnClearsTheSignInClock(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	f.script(t, "err Failed to authenticate")
	f.start(t)
	f.waitFor(t, KnowledgeSyncAuthFailing)
	f.setSwitch(false)
	f.clock.tick(t)
	if rec := f.waitFor(t, KnowledgeSyncStopped); rec.AuthFailingSince != nil {
		t.Fatalf("row %+v", rec)
	}
	f.script(t)
	f.setSwitch(true)
	f.clock.tick(t)
	if rec := f.waitFor(t, KnowledgeSyncRunning); rec.AuthFailingSince != nil {
		t.Fatalf("row %+v", rec)
	}
}

func TestAnObThatIgnoresSIGTERMIsKilledAfterTenSeconds(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	f.script(t, "ignore-term")
	f.start(t)
	pid := f.waitFor(t, KnowledgeSyncRunning).PID
	syncEventually(t, "the fake's script", func() bool { return len(f.starts()) == 1 })
	f.setSwitch(false)
	f.clock.tick(t) // SIGTERM, then a wait of 10s
	time.Sleep(200 * time.Millisecond)
	if !obsidiansync.Alive(pid) || f.row(t).State != KnowledgeSyncRunning {
		t.Fatalf("ob ended on SIGTERM: %+v", f.row(t))
	}
	f.clock.fire(t, knowledgeSyncStopGrace)
	f.waitFor(t, KnowledgeSyncStopped)
	if obsidiansync.Alive(pid) {
		t.Fatal("ob is alive")
	}
}

func TestTheVaultStoppedOrMissingSaysWhich(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	gone := f.vault + "/gone"
	f.settings.set(config.KnowledgeConfig{Obsidian: config.KnowledgeObsidianConfig{Vault: gone, RunSync: true}})
	f.start(t)
	if rec := f.waitFor(t, KnowledgeSyncStopped); rec.Detail != "the vault folder "+gone+" does not exist" {
		t.Fatalf("row %+v", rec)
	}
	file := f.vault + "/file"
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	f.settings.set(config.KnowledgeConfig{Obsidian: config.KnowledgeObsidianConfig{Vault: file, RunSync: true}})
	f.clock.tick(t)
	syncEventually(t, "not a folder", func() bool { return f.row(t).Detail == "the vault folder "+file+" is not a folder" })
	f.settings.set(config.KnowledgeConfig{Obsidian: config.KnowledgeObsidianConfig{RunSync: true}})
	f.clock.tick(t)
	syncEventually(t, "no vault", func() bool { return f.row(t).Detail == "no vault set" })
	if n := len(f.starts()); n != 0 {
		t.Fatalf("%d starts", n)
	}
}

func TestAChangedVaultRestartsObOnIt(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	f.start(t)
	first := f.waitFor(t, KnowledgeSyncRunning).PID
	other := t.TempDir()
	f.settings.set(config.KnowledgeConfig{Obsidian: config.KnowledgeObsidianConfig{Vault: other, RunSync: true}})
	f.clock.tick(t)
	syncEventually(t, "ob on the new vault", func() bool { return len(obsidiansynctest.Starts(other)) == 1 })
	if rec := f.waitFor(t, KnowledgeSyncRunning); rec.PID != obsidiansynctest.Starts(other)[0].PID || obsidiansync.Alive(first) {
		t.Fatalf("row %+v; first ob alive %v", rec, obsidiansync.Alive(first))
	}
}

func TestObMissingFromThePathIsNotInstalled(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	f.command = func() (string, error) { return "", errors.New(`exec: "ob": executable file not found in $PATH`) }
	f.start(t)
	rec := f.waitFor(t, KnowledgeSyncNotInstalled)
	if rec.Detail != "ob is not on Legato's PATH; install obsidian-headless@0.0.14" {
		t.Fatalf("row %+v", rec)
	}
	if items := knowledgeAlerts(t, NewKnowledgeSyncAttentionAdapter(f.db)); len(items) != 1 || items[0].Title != "Obsidian Sync: ob is not installed" {
		t.Fatalf("items %+v", items)
	}
}

func TestShuttingDownStopsObAndSaysLegatoStopped(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	f.start(t)
	pid := f.waitFor(t, KnowledgeSyncRunning).PID
	f.stop(t)
	rec := f.row(t)
	if rec.State != KnowledgeSyncStopped || rec.Detail != "Legato stopped" || rec.PID != 0 || obsidiansync.Alive(pid) {
		t.Fatalf("row %+v", rec)
	}
}

// orphan is an ob an earlier Legato left running on the vault, recorded in
// the row: the fake, as this test's child, reaped when it ends.
func (f *syncFixture) orphan(t *testing.T) int {
	t.Helper()
	p, err := obsidiansync.Start(os.Args[0], f.vault)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for range p.Events() {
		}
	}()
	t.Cleanup(func() { _ = obsidiansync.StopPID(p.PID(), time.After(time.Second)) })
	syncEventually(t, "the orphan", func() bool { return len(f.starts()) == 1 })
	now := f.clock.Now()
	if err := f.db.PutKnowledgeSync(context.Background(), store.KnowledgeSyncRecord{State: KnowledgeSyncRunning, Since: &now, PID: p.PID()}, nil); err != nil {
		t.Fatal(err)
	}
	return p.PID()
}

func TestAnOrphanObOnThisVaultIsStoppedBeforeANewOneStarts(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	pid := f.orphan(t)
	f.cmdline = func(p int) (obsidiansync.CommandLine, error) {
		if p != pid {
			return obsidiansync.CommandLine{}, errors.New("no such process")
		}
		return obsidiansync.CommandLine{Args: []string{"node", "/usr/lib/node_modules/obsidian-headless/bin/ob", "sync", "--continuous", "--path", f.vault}}, nil
	}
	f.start(t)
	syncEventually(t, "the new start", func() bool { return len(f.starts()) == 2 })
	if obsidiansync.Alive(pid) {
		t.Fatal("the orphan is alive beside the new ob")
	}
}

func TestAProcessAtTheRecordedPIDThatIsNotObIsLeftAlone(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	pid := f.orphan(t)
	f.cmdline = func(int) (obsidiansync.CommandLine, error) {
		return obsidiansync.CommandLine{Args: []string{"/usr/bin/vim", "notes.md"}}, nil
	}
	f.start(t)
	syncEventually(t, "the new start", func() bool { return len(f.starts()) == 2 })
	if !obsidiansync.Alive(pid) {
		t.Fatal("another program was stopped")
	}
}

func knowledgeAlerts(t *testing.T, a *KnowledgeSyncAttentionAdapter) []AttentionInput {
	t.Helper()
	items, err := a.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return items
}

// A holder that takes over with the switch already off still stops the ob
// the last holder left, before it forgets the PID.
func TestTheSwitchOffStopsAnObAnEarlierLegatoLeft(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	pid := f.orphan(t)
	f.cmdline = func(p int) (obsidiansync.CommandLine, error) {
		if p != pid {
			return obsidiansync.CommandLine{}, errors.New("no such process")
		}
		return obsidiansync.CommandLine{Args: []string{"ob", "sync", "--continuous", "--path", f.vault}}, nil
	}
	f.setSwitch(false)
	f.start(t)
	rec := f.waitFor(t, KnowledgeSyncStopped)
	if rec.PID != 0 || obsidiansync.Alive(pid) {
		t.Fatalf("row %+v, the orphan alive %v", rec, obsidiansync.Alive(pid))
	}
}

// flakyKnowledgeSyncStore refuses writes while failing is set.
type flakyKnowledgeSyncStore struct {
	*store.Store
	mu       sync.Mutex
	failing  bool
	attempts int
}

func (s *flakyKnowledgeSyncStore) PutKnowledgeSync(ctx context.Context, rec store.KnowledgeSyncRecord, consumed *time.Time) error {
	s.mu.Lock()
	s.attempts++
	failing := s.failing
	s.mu.Unlock()
	if failing {
		return errors.New("disk is full")
	}
	return s.Store.PutKnowledgeSync(ctx, rec, consumed)
}

func (s *flakyKnowledgeSyncStore) set(failing bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failing = failing
}

func (s *flakyKnowledgeSyncStore) tried() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.attempts
}

// A state that could not be written is written again on the next tick,
// so every process's health and Attention catch up once the database does.
func TestAStateThatFailedToSaveIsSavedAtTheNextTick(t *testing.T) {
	f := newSyncFixture(t)
	t.Parallel()
	now := f.clock.Now()
	if err := f.db.PutKnowledgeSync(context.Background(), store.KnowledgeSyncRecord{State: KnowledgeSyncNotLoggedIn, Detail: "run ob login on this host", Since: &now}, nil); err != nil {
		t.Fatal(err)
	}
	flaky := &flakyKnowledgeSyncStore{Store: f.db, failing: true}
	f.store = flaky
	f.setSwitch(false)
	f.start(t)
	syncEventually(t, "a refused write", func() bool { return flaky.tried() > 0 })
	flaky.set(false)
	f.clock.tick(t)
	f.waitFor(t, KnowledgeSyncStopped)
}
