package service

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/obsidianvault"
	"github.com/cpave3/legato/internal/engine/store"
)

// Legato never syncs a folder another sync owns (LEG-849). Before each
// start of ob, and every 30 seconds whatever the state, the supervisor
// looks for another ob on the vault (check 1), a running desktop app with
// an overlapping vault open (check 2), and an app that merely knows one
// (check 3, which the operator confirms once per vault). See
// docs/ai/knowledge.md § Another sync of the vault.

const (
	// knowledgeSyncCheckEvery is how often checks 1-3 run.
	knowledgeSyncCheckEvery = 30 * time.Second
	// knowledgeSyncLockWait is how long a lock of Legato's own ob may stay
	// fresh after it ends: ob's 5 seconds, and one more.
	knowledgeSyncLockWait = 6 * time.Second
)

// The kinds of knowledge_sync.duplicate, beside the installs of
// obsidianvault (native, flatpak, snap).
const (
	KnowledgeSyncDuplicateOb          = "ob"
	KnowledgeSyncDuplicateUnsupported = "unsupported"
)

const knowledgeSyncUnsupportedDetail = "cannot check for the Obsidian app on this system"

// KnowledgeSyncKnown is an app install that knows a vault overlapping the
// one Legato syncs: Path is the vault as the app lists it, or the
// install's config folder when Err says its vaults cannot be read.
type KnowledgeSyncKnown struct {
	Kind         string
	Path         string
	Unresolvable bool
	Err          string
}

// knowledgeSyncFinding is what one check found: the first duplicate, in
// the order ob, native, flatpak, snap, with the detail the operator reads,
// and every install and known vault that asks for confirmation.
type knowledgeSyncFinding struct {
	dup    *store.KnowledgeSyncDuplicate
	detail string
	known  []KnowledgeSyncKnown
}

// HostDesktopApps lists this host's installs of the Obsidian app.
func HostDesktopApps() ([]obsidianvault.DesktopApp, error) {
	return obsidianvault.DesktopApps(obsidianvault.HostEnv())
}

// KnowledgeDesktopConfirmed says whether the operator confirmed the app
// for the vault as typed now: knowledge.obsidian.desktop_confirmed equals
// knowledge.obsidian.vault, one trailing / aside.
func KnowledgeDesktopConfirmed(o config.KnowledgeObsidianConfig) bool {
	return o.DesktopConfirmed != "" && strings.TrimSuffix(o.DesktopConfirmed, "/") == strings.TrimSuffix(o.Vault, "/")
}

// desktopSyncs applies checks 2 and 3 to the desktop app's installs. An
// install whose vault list cannot be read counts as knowing the vault: a
// duplicate when it may run, else a known vault. An error listing the
// installs refuses (kind unsupported), since Legato cannot tell.
func desktopSyncs(vault string, apps []obsidianvault.DesktopApp, err error, now time.Time) knowledgeSyncFinding {
	if err != nil {
		return unsupportedFinding(err, now)
	}
	var f knowledgeSyncFinding
	for _, app := range apps {
		f.addApp(app, vault, now)
	}
	return f
}

// unsupportedFinding refuses when the app's installs cannot be listed.
func unsupportedFinding(err error, now time.Time) knowledgeSyncFinding {
	f := knowledgeSyncFinding{
		dup:    &store.KnowledgeSyncDuplicate{Kind: KnowledgeSyncDuplicateUnsupported, DetectedAt: now},
		detail: knowledgeSyncUnsupportedDetail,
	}
	if !errors.Is(err, obsidianvault.ErrUnsupported) {
		f.detail = fmt.Sprintf("cannot check for the Obsidian app: %v", err)
	}
	return f
}

// found records a duplicate; the first one found is the one kept.
func (f *knowledgeSyncFinding) found(kind, path, detail string, now time.Time) {
	if f.dup == nil {
		f.dup, f.detail = &store.KnowledgeSyncDuplicate{Kind: kind, Path: path, DetectedAt: now}, detail
	}
}

// addApp applies checks 2 and 3 to one install of the app.
func (f *knowledgeSyncFinding) addApp(app obsidianvault.DesktopApp, vault string, now time.Time) {
	for _, v := range app.Vaults {
		if v.Unresolvable || obsidianvault.Overlaps(v.Path, vault) {
			f.addVault(app, v, now)
		}
	}
	if app.Vaults != nil || app.Err == "" {
		return
	}
	if app.Running {
		f.found(app.Install, app.ConfigDir, fmt.Sprintf("the Obsidian app (%s) may be running, and Legato cannot read its vaults: %s", app.Install, app.Err), now)
		return
	}
	f.known = append(f.known, KnowledgeSyncKnown{Kind: app.Install, Path: app.ConfigDir, Err: app.Err})
}

// addVault is a vault of the install that overlaps this one: a duplicate
// while the app runs with it open, else a known vault.
func (f *knowledgeSyncFinding) addVault(app obsidianvault.DesktopApp, v obsidianvault.KnownVault, now time.Time) {
	if !app.Running || !v.Open {
		f.known = append(f.known, KnowledgeSyncKnown{Kind: app.Install, Path: v.Path, Unresolvable: v.Unresolvable})
		return
	}
	detail := fmt.Sprintf("the Obsidian app (%s) is running with %s open", app.Install, v.Path)
	if v.Unresolvable {
		detail += ", a sandboxed path Legato cannot check"
	}
	f.found(app.Install, v.Path, detail, now)
}

// foreignOb is check 1: a fresh .sync.lock in the vault, or in a folder
// holding it, while Legato's own ob does not run and has not ended in the
// last knowledgeSyncLockWait. It returns the folder and why, or "". A lock
// in the vault that cannot be read counts as fresh; a folder above it that
// cannot be looked into is passed over. Vaults inside this one are not
// looked for.
func (s *KnowledgeSync) foreignOb(vault string, now time.Time) (string, string) {
	if s.proc != nil || (!s.ownExit.IsZero() && now.Sub(s.ownExit) < knowledgeSyncLockWait) {
		return "", ""
	}
	fresh, err := obsidianvault.SyncLockFresh(vault, now)
	switch {
	case err != nil:
		return vault, fmt.Sprintf("cannot read the vault's sync lock, so another ob sync may hold it: %v", err)
	case fresh:
		return vault, knowledgeSyncAnotherDetail
	}
	for dir := filepath.Dir(vault); ; dir = filepath.Dir(dir) {
		// codeeval-ignore lost-errors/error-to-success: a folder above the vault that cannot be looked into is passed over (docs/ai/knowledge.md § Another sync of the vault, a limit); counting it would let a folder of another user's in /tmp stop every sync.
		if fresh, _ := obsidianvault.SyncLockFresh(dir, now); fresh {
			return dir, fmt.Sprintf("another ob sync is running for %s, which holds the vault", dir)
		}
		if filepath.Dir(dir) == dir {
			return "", ""
		}
	}
}

// check runs checks 1-3 on the vault now.
func (s *KnowledgeSync) check(vault string) knowledgeSyncFinding {
	now := s.opts.Now()
	s.lastCheck = now
	apps, err := s.opts.DesktopApps()
	f := desktopSyncs(vault, apps, err, now)
	if dir, why := s.foreignOb(vault, now); dir != "" {
		f.dup, f.detail = &store.KnowledgeSyncDuplicate{Kind: KnowledgeSyncDuplicateOb, Path: dir, DetectedAt: now}, why
	}
	return f
}

// refused records why ob may not start, when it may not: another sync
// (which waits for Try again), or a known vault not confirmed. It says
// whether it refused.
func (s *KnowledgeSync) refused(ctx context.Context, t syncTarget, f knowledgeSyncFinding, consumed *time.Time) bool {
	switch {
	case f.dup != nil:
		s.anotherSync(ctx, f, consumed)
	case len(f.known) > 0 && !t.confirmed:
		s.set(ctx, s.next(KnowledgeSyncNeedsConfirmation, knowledgeSyncConfirmDetail(f.known), 0), consumed)
	default:
		return false
	}
	return true
}

// anotherSync records a duplicate found by a check: the state waits for
// Try again.
func (s *KnowledgeSync) anotherSync(ctx context.Context, f knowledgeSyncFinding, consumed *time.Time) {
	next := s.next(KnowledgeSyncAnotherSync, f.detail, 0)
	next.Duplicate = f.dup
	s.set(ctx, next, consumed)
}

func knowledgeSyncConfirmDetail(known []KnowledgeSyncKnown) string {
	detail := "Obsidian on this machine knows " + known[0].Path
	if n := len(known) - 1; n > 0 {
		detail += fmt.Sprintf(" and %d more", n)
	}
	return detail + "; confirm in Settings › Knowledge that it will not sync the vault too"
}

// recheck is the 30-second check: it stops a running ob for another sync;
// while stopped for one it keeps the duplicate current, never restarting
// ob; and it ends a wait for confirmation that no longer applies. It says
// whether it acted on ob.
func (s *KnowledgeSync) recheck(ctx context.Context, t syncTarget) bool {
	f := s.check(t.vault)
	switch {
	case s.proc != nil:
		if f.dup == nil {
			return false
		}
		s.stopOb()
		s.anotherSync(ctx, f, nil)
		return true
	case s.rec.State == KnowledgeSyncAnotherSync:
		if !sameDuplicate(s.rec.Duplicate, f.dup) {
			next := s.rec
			next.Duplicate = f.dup
			s.set(ctx, next, nil)
		}
	case s.rec.State == KnowledgeSyncNeedsConfirmation:
		if f.dup != nil || len(f.known) == 0 || t.confirmed {
			s.startChecked(ctx, t, f, nil)
			return true
		}
	}
	return false
}

// sameDuplicate compares what was found and where, not when.
func sameDuplicate(a, b *store.KnowledgeSyncDuplicate) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Kind == b.Kind && a.Path == b.Path
}
