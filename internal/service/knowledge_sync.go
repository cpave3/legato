package service

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/obsidiansync"
	"github.com/cpave3/legato/internal/engine/obsidianvault"
	"github.com/cpave3/legato/internal/engine/store"
)

// Obsidian Sync run by Legato (LEG-848): the one process of a data folder
// that holds knowledge-sync.lock supervises `ob sync --continuous` for the
// vault while knowledge.obsidian.run_sync is on, and keeps how it stands in
// the knowledge_sync row, which every process reports. See
// docs/ai/knowledge.md § Legato runs Obsidian Sync.

// The states of knowledge_sync.
const (
	KnowledgeSyncRunning      = "running"
	KnowledgeSyncSynced       = "synced"
	KnowledgeSyncRestarting   = "restarting"
	KnowledgeSyncNotLoggedIn  = "not_logged_in"
	KnowledgeSyncNotSetUp     = "not_set_up"
	KnowledgeSyncAnotherSync  = "another_sync"
	KnowledgeSyncAuthFailing  = "auth_failing"
	KnowledgeSyncNotInstalled = "not_installed"
	KnowledgeSyncStopped      = "stopped"
	// KnowledgeSyncNeedsConfirmation: the desktop app knows the vault, and
	// the operator has not confirmed it will not sync it too (LEG-849).
	KnowledgeSyncNeedsConfirmation = "needs_confirmation"
)

const (
	// KnowledgeSyncTick is how often the holder reads the settings and a
	// retry request, and looks at its clocks.
	KnowledgeSyncTick = 5 * time.Second
	// knowledgeSyncStopGrace is how long ob has after SIGTERM before
	// SIGKILL.
	knowledgeSyncStopGrace = 10 * time.Second
	// knowledgeSyncFresh is how long a "Fully synced" keeps ob synced.
	knowledgeSyncFresh = 90 * time.Second
	// knowledgeSyncAuthLimit is how long ob may fail to sign in before
	// Legato stops it.
	knowledgeSyncAuthLimit = 5 * time.Minute
	// The restart wait: from the first, doubling to the most, and back to
	// the first after ob has run for knowledgeSyncSteady.
	knowledgeSyncFirstWait = 5 * time.Second
	knowledgeSyncMostWait  = 5 * time.Minute
	knowledgeSyncSteady    = 10 * time.Minute
)

// The details the operator reads.
const (
	knowledgeSyncOffDetail         = "turned off in Settings"
	knowledgeSyncShutdownDetail    = "Legato stopped"
	knowledgeSyncAuthStopDetail    = "stopped after 5 minutes of failed sign-in"
	knowledgeSyncAuthDetail        = "ob cannot sign in to Obsidian; Legato stops it after 5 minutes of this"
	knowledgeSyncNotInstalled      = "ob is not on Legato's PATH; install obsidian-headless@0.0.14"
	knowledgeSyncNotLoggedInDetail = "run ob login on this host"
	knowledgeSyncAnotherDetail     = "another ob sync is running for this vault"
)

// KnowledgeSyncStore keeps the knowledge_sync row; *store.Store is one.
type KnowledgeSyncStore interface {
	KnowledgeSync(ctx context.Context) (store.KnowledgeSyncRecord, error)
	PutKnowledgeSync(ctx context.Context, rec store.KnowledgeSyncRecord, consumed *time.Time) error
}

// KnowledgeSyncOptions is what the supervisor runs with; the functions are
// the tests' seams.
type KnowledgeSyncOptions struct {
	Store    KnowledgeSyncStore
	Settings KnowledgeSettings
	// Command finds ob; exec.LookPath("ob") when nil.
	Command func() (string, error)
	Now     func() time.Time
	After   func(time.Duration) <-chan time.Time
	// CommandLine reads a process's command line, to know an ob an earlier
	// Legato left running (obsidiansync.ReadCommandLine when nil).
	CommandLine func(pid int) (obsidiansync.CommandLine, error)
	// DesktopApps lists the desktop app's installs (LEG-849);
	// HostDesktopApps when nil.
	DesktopApps func() ([]obsidianvault.DesktopApp, error)
	Logf        func(string, ...any)
}

// KnowledgeSync supervises ob. Its fields belong to Run's goroutine.
type KnowledgeSync struct {
	opts KnowledgeSyncOptions
	// rec is the row as this holder last wrote it.
	rec  store.KnowledgeSyncRecord
	proc *obsidiansync.Process
	// vault is the path ob was started with; startedAt when.
	vault      string
	startedAt  time.Time
	sawAnother bool
	wait       time.Duration
	restartAt  time.Time
	// unsaved is set while rec could not be written; unsavedRetry is the
	// retry request that write was to clear.
	unsaved      bool
	unsavedRetry *time.Time
	// lastCheck is when checks 1-3 last ran; ownExit when this holder's ob
	// last ended, or when it took the lock (LEG-849).
	lastCheck time.Time
	ownExit   time.Time
}

func NewKnowledgeSync(opts KnowledgeSyncOptions) *KnowledgeSync {
	if opts.Command == nil {
		opts.Command = func() (string, error) { return exec.LookPath("ob") }
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.After == nil {
		opts.After = time.After
	}
	if opts.CommandLine == nil {
		opts.CommandLine = obsidiansync.ReadCommandLine
	}
	if opts.DesktopApps == nil {
		opts.DesktopApps = HostDesktopApps
	}
	if opts.Logf == nil {
		opts.Logf = log.Printf
	}
	return &KnowledgeSync{opts: opts}
}

// Run supervises ob until ctx ends, then stops it and writes stopped. Only
// the holder of knowledge-sync.lock runs it, as soon as it takes the lock:
// it stops an ob an earlier Legato left, then waits knowledgeSyncLockWait
// before anything else, so a lock of Legato's own is never taken for
// another sync (LEG-849).
func (s *KnowledgeSync) Run(ctx context.Context) {
	rec, err := s.opts.Store.KnowledgeSync(ctx)
	if err != nil {
		s.opts.Logf("knowledge: Obsidian Sync: read its state: %v", err)
	}
	s.rec = rec
	if t, err := s.desired(ctx); err == nil && t.configured != "" {
		s.stopOrphan(t.configured)
	}
	select {
	case <-ctx.Done():
		s.shutdown()
		return
	case <-s.opts.After(knowledgeSyncLockWait):
	}
	s.tick(ctx)
	tick := s.opts.After(KnowledgeSyncTick)
	for {
		select {
		case <-ctx.Done():
			s.shutdown()
			return
		case <-tick:
			s.tick(ctx)
			tick = s.opts.After(KnowledgeSyncTick)
		case ev := <-s.events():
			if ev.Exit != nil {
				s.exited(ctx, *ev.Exit)
			} else {
				s.line(ctx, ev.Line)
			}
		}
	}
}

// events are ob's, or a channel that never yields while none runs.
func (s *KnowledgeSync) events() <-chan obsidiansync.Event {
	if s.proc == nil {
		return nil
	}
	return s.proc.Events()
}

// tick reads the switch, the vault and a retry request, and acts on them
// and on the clocks.
func (s *KnowledgeSync) tick(ctx context.Context) {
	s.flush(ctx)
	target, err := s.desired(ctx)
	if err != nil {
		s.opts.Logf("knowledge: Obsidian Sync: read the settings: %v", err)
		return
	}
	row, err := s.opts.Store.KnowledgeSync(ctx)
	if err != nil {
		s.opts.Logf("knowledge: Obsidian Sync: read its state: %v", err)
		return
	}
	vault := target.vault
	if vault == "" {
		s.halt(ctx, target, row.RetryRequestedAt)
		return
	}
	if s.proc != nil && s.vault != vault {
		s.stopOb()
		s.startOb(ctx, target, nil)
		return
	}
	if s.opts.Now().Sub(s.lastCheck) >= knowledgeSyncCheckEvery && s.recheck(ctx, target) {
		return
	}
	if retry := row.RetryRequestedAt; retry != nil && s.retry(ctx, target, retry) {
		return
	}
	s.advance(ctx, target)
}

// syncTarget is what the settings ask of the supervisor: the vault ob
// should run on, or "" and why it should not run; configured is the vault
// set, whether or not ob should run on it; confirmed, whether the operator
// confirmed the desktop app for it.
type syncTarget struct {
	vault, configured, why string
	confirmed              bool
}

// desired reads the settings into a syncTarget.
func (s *KnowledgeSync) desired(ctx context.Context) (syncTarget, error) {
	cfg, err := s.opts.Settings.Effective(ctx)
	if err != nil {
		return syncTarget{}, err
	}
	o := cfg.Knowledge.Obsidian
	t := syncTarget{configured: expandHome(o.Vault), confirmed: KnowledgeDesktopConfirmed(o)}
	if o.Vault == "" {
		t.configured = ""
	}
	switch {
	case !o.RunSync:
		t.why = knowledgeSyncOffDetail
		return t, nil
	case o.Vault == "":
		t.why = "no vault set"
		return t, nil
	}
	fi, err := os.Stat(t.configured)
	switch {
	case os.IsNotExist(err):
		t.why = fmt.Sprintf("the vault folder %s does not exist", o.Vault)
	case err != nil:
		t.why = fmt.Sprintf("the vault folder %s cannot be read: %v", o.Vault, err)
	case !fi.IsDir():
		t.why = fmt.Sprintf("the vault folder %s is not a folder", o.Vault)
	default:
		t.vault = t.configured
	}
	return t, nil
}

// halt stops ob, and one an earlier Legato left on the configured vault
// before its PID is forgotten, and writes stopped with why, clearing a
// retry request, the sign-in clock and the duplicate: turning the switch
// on again starts afresh, with its checks.
func (s *KnowledgeSync) halt(ctx context.Context, target syncTarget, retry *time.Time) {
	why := target.why
	s.stopOb()
	if target.configured != "" {
		s.stopOrphan(target.configured)
	}
	s.wait = 0
	if s.rec.State == KnowledgeSyncStopped && s.rec.Detail == why && retry == nil && s.rec.Duplicate == nil {
		return
	}
	next := s.next(KnowledgeSyncStopped, why, 0)
	next.AuthFailingSince = nil
	s.set(ctx, next, retry)
}

// KnowledgeSyncWaitsForRetry says whether a state waits for Try again (or
// the switch turned off and on): what the card offers it for.
func KnowledgeSyncWaitsForRetry(rec store.KnowledgeSyncRecord) bool {
	switch rec.State {
	case KnowledgeSyncNotLoggedIn, KnowledgeSyncNotSetUp, KnowledgeSyncAnotherSync, KnowledgeSyncNotInstalled:
		return true
	case KnowledgeSyncAuthFailing:
		return rec.PID == 0
	}
	return false
}

// retry consumes a retry request: in a state that waits for one, or while
// ob waits to restart, a request made since the state began starts ob at
// once; otherwise it is cleared and ignored. It says whether it started ob.
func (s *KnowledgeSync) retry(ctx context.Context, t syncTarget, retry *time.Time) bool {
	waits := KnowledgeSyncWaitsForRetry(s.rec) || s.rec.State == KnowledgeSyncRestarting
	if waits && (s.rec.Since == nil || retry.After(*s.rec.Since)) {
		s.wait = 0
		s.rec.AuthFailingSince = nil
		s.startOb(ctx, t, retry)
		return true
	}
	s.set(ctx, s.rec, retry)
	return false
}

// advance acts on the clocks: synced going stale, the sign-in limit, and
// the restart wait; and on a confirmation, read each tick.
func (s *KnowledgeSync) advance(ctx context.Context, t syncTarget) {
	now := s.opts.Now()
	switch {
	case s.proc != nil:
		s.watch(ctx, now)
	case s.rec.State == KnowledgeSyncRestarting && s.authExpired(now):
		s.authStop(ctx)
	case s.rec.State == KnowledgeSyncRestarting && now.Before(s.restartAt):
	case KnowledgeSyncWaitsForRetry(s.rec):
	case s.rec.State == KnowledgeSyncNeedsConfirmation && !t.confirmed:
	default:
		s.startOb(ctx, t, nil)
	}
}

// watch looks at a running ob's clocks: the sign-in limit, and a "Fully
// synced" grown stale.
func (s *KnowledgeSync) watch(ctx context.Context, now time.Time) {
	switch {
	case s.authExpired(now):
		s.stopOb()
		s.authStop(ctx)
	case s.rec.State == KnowledgeSyncSynced && s.rec.LastSyncedAt != nil && now.Sub(*s.rec.LastSyncedAt) > knowledgeSyncFresh:
		s.set(ctx, s.next(KnowledgeSyncRunning, "", s.rec.PID), nil)
	}
}

// authExpired says whether ob has failed to sign in for the limit. The
// clock carries over restarts; only a "Fully synced" or Try again clears
// it.
func (s *KnowledgeSync) authExpired(now time.Time) bool {
	since := s.rec.AuthFailingSince
	return since != nil && now.Sub(*since) >= knowledgeSyncAuthLimit
}

// authStop records that Legato stopped ob for failing to sign in: a new
// since, so a new alert.
func (s *KnowledgeSync) authStop(ctx context.Context) {
	s.set(ctx, s.next(KnowledgeSyncAuthFailing, knowledgeSyncAuthStopDetail, 0), nil)
}

// startOb starts ob on the vault unless a check refuses it, first stopping
// one an earlier Legato left running there.
func (s *KnowledgeSync) startOb(ctx context.Context, t syncTarget, consumed *time.Time) {
	s.startChecked(ctx, t, s.check(t.vault), consumed)
}

// startChecked starts ob after checks that found f. A start clears the
// duplicate.
func (s *KnowledgeSync) startChecked(ctx context.Context, t syncTarget, f knowledgeSyncFinding, consumed *time.Time) {
	if s.refused(ctx, t, f, consumed) {
		return
	}
	vault := t.vault
	path, err := s.opts.Command()
	if err != nil {
		s.set(ctx, s.next(KnowledgeSyncNotInstalled, knowledgeSyncNotInstalled, 0), consumed)
		return
	}
	s.stopOrphan(vault)
	proc, err := obsidiansync.Start(path, vault)
	if err != nil {
		s.restartLater(ctx, fmt.Sprintf("ob could not start (%v)", err), consumed)
		return
	}
	s.proc, s.vault, s.startedAt, s.sawAnother = proc, vault, s.opts.Now(), false
	s.set(ctx, s.next(KnowledgeSyncRunning, "", proc.PID()), consumed)
}

// stopOrphan stops the ob at the recorded PID when its command line is ob
// syncing vault: Legato's own, left by a process that ended without
// stopping it. Any other process there is left alone.
func (s *KnowledgeSync) stopOrphan(vault string) {
	pid := s.rec.PID
	if pid == 0 || s.proc != nil || !obsidiansync.Alive(pid) {
		return
	}
	cl, err := s.opts.CommandLine(pid)
	if err != nil || !cl.Syncs(vault) {
		return
	}
	s.opts.Logf("knowledge: Obsidian Sync: stopping ob (pid %d), left running by an earlier Legato", pid)
	if !obsidiansync.StopPID(pid, s.opts.After(knowledgeSyncStopGrace)) {
		s.opts.Logf("knowledge: Obsidian Sync: ob (pid %d) did not stop", pid)
	}
}

// stopOb stops this holder's ob, if one runs.
func (s *KnowledgeSync) stopOb() {
	if s.proc == nil {
		return
	}
	s.proc.Stop(s.opts.After(knowledgeSyncStopGrace))
	s.proc, s.ownExit = nil, s.opts.Now()
}

// line reads what ob printed.
func (s *KnowledgeSync) line(ctx context.Context, text string) {
	switch {
	case strings.Contains(text, obsidiansync.LineFullySynced):
		next := s.next(KnowledgeSyncSynced, "", s.rec.PID)
		now := s.opts.Now()
		next.LastSyncedAt, next.AuthFailingSince = &now, nil
		s.set(ctx, next, nil)
	case strings.Contains(text, obsidiansync.LineAuthFailing):
		if s.rec.State == KnowledgeSyncAuthFailing {
			return
		}
		next := s.next(KnowledgeSyncAuthFailing, knowledgeSyncAuthDetail, s.rec.PID)
		if next.AuthFailingSince == nil {
			now := s.opts.Now()
			next.AuthFailingSince = &now
		}
		s.set(ctx, next, nil)
	case strings.Contains(text, obsidiansync.LineAnotherSync):
		s.sawAnother = true
	}
}

// exited reads how ob ended: the exits that wait for the operator, or a
// restart after a wait.
func (s *KnowledgeSync) exited(ctx context.Context, exit obsidiansync.Exit) {
	s.proc, s.ownExit = nil, s.opts.Now()
	switch {
	case exit.Code == obsidiansync.ExitNotLoggedIn:
		s.set(ctx, s.next(KnowledgeSyncNotLoggedIn, knowledgeSyncNotLoggedInDetail, 0), nil)
	case exit.Code == obsidiansync.ExitNotSetUp:
		s.set(ctx, s.next(KnowledgeSyncNotSetUp, fmt.Sprintf("run ob sync-setup --path %s on this host", s.vault), 0), nil)
	case exit.Code == 1 && s.sawAnother:
		s.anotherSync(ctx, knowledgeSyncFinding{
			dup:    &store.KnowledgeSyncDuplicate{Kind: KnowledgeSyncDuplicateOb, Path: s.vault, DetectedAt: s.opts.Now()},
			detail: knowledgeSyncAnotherDetail,
		}, nil)
	default:
		s.restartLater(ctx, fmt.Sprintf("ob exited (%s)", exit), nil)
	}
}

// restartLater waits to start ob again: knowledgeSyncFirstWait, doubling up
// to knowledgeSyncMostWait, and the first again after a steady run.
func (s *KnowledgeSync) restartLater(ctx context.Context, why string, consumed *time.Time) {
	now := s.opts.Now()
	if s.wait == 0 || now.Sub(s.startedAt) >= knowledgeSyncSteady {
		s.wait = knowledgeSyncFirstWait
	} else {
		s.wait = min(2*s.wait, knowledgeSyncMostWait)
	}
	s.restartAt = now.Add(s.wait)
	detail := fmt.Sprintf("%s; trying again in %ds", why, int(s.wait/time.Second))
	s.set(ctx, s.next(KnowledgeSyncRestarting, detail, 0), consumed)
}

// shutdown stops ob as Legato ends and says so, so no process reports a
// dead ob.
func (s *KnowledgeSync) shutdown() {
	s.stopOb()
	s.set(context.Background(), s.next(KnowledgeSyncStopped, knowledgeSyncShutdownDetail, 0), nil)
}

// next is the row in a state, keeping the sign-in and synced times; the
// duplicate is the caller's to set.
func (s *KnowledgeSync) next(state, detail string, pid int) store.KnowledgeSyncRecord {
	return store.KnowledgeSyncRecord{
		State: state, Detail: detail, PID: pid, Since: s.rec.Since,
		AuthFailingSince: s.rec.AuthFailingSince, LastSyncedAt: s.rec.LastSyncedAt,
	}
}

// set writes the row, with since moved to now unless next goes on the same
// stretch: one ob up (running and synced are one), or the same ob failing
// to sign in.
func (s *KnowledgeSync) set(ctx context.Context, next store.KnowledgeSyncRecord, consumed *time.Time) {
	if !sameKnowledgeSyncStretch(s.rec, next) {
		now := s.opts.Now()
		next.Since = &now
		s.opts.Logf("knowledge: Obsidian Sync: %s %s", next.State, next.Detail)
	}
	next.RetryRequestedAt = nil
	s.rec = next
	s.save(ctx, consumed)
}

// save writes rec, or leaves it unsaved for the next tick's flush.
func (s *KnowledgeSync) save(ctx context.Context, consumed *time.Time) {
	if err := s.opts.Store.PutKnowledgeSync(ctx, s.rec, consumed); err != nil {
		s.opts.Logf("knowledge: Obsidian Sync: write its state: %v", err)
		s.unsaved, s.unsavedRetry = true, consumed
		return
	}
	s.unsaved, s.unsavedRetry = false, nil
}

// flush writes again a state an earlier write failed to keep, so every
// process's health and Attention catch up once the database does.
func (s *KnowledgeSync) flush(ctx context.Context) {
	if s.unsaved {
		s.save(ctx, s.unsavedRetry)
	}
}

func sameKnowledgeSyncStretch(was, next store.KnowledgeSyncRecord) bool {
	switch {
	case was.Since == nil:
		return false
	case next.PID == 0:
		return was.PID == 0 && was.State == next.State && was.Detail == next.Detail
	case was.PID != next.PID:
		return false
	}
	up := func(state string) bool { return state == KnowledgeSyncRunning || state == KnowledgeSyncSynced }
	return was.State == next.State || (up(was.State) && up(next.State))
}
