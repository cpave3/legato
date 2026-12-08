package service

import (
	"context"
	"fmt"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

// KnowledgeHealthReport is the knowledge base's health with what the last
// scan of its root recorded (LEG-846). The scan fields are nil before the
// first scan: PageCount and Conflicted until a scan has completed,
// UnavailableSince and ScanError while the root can be read. Each comes
// from the database, so every Legato on the data folder reports the same.
type KnowledgeHealthReport struct {
	KnowledgeHealth
	LastScanAt       *time.Time
	PageCount        *int
	Conflicted       *int
	UnavailableSince *time.Time
	ScanError        *string
	Sync             KnowledgeSyncReport
	// Ob is ob for Obsidian Sync (LEG-850): nil while Legato does not run
	// it, else found at most a minute ago.
	Ob *ObReport
}

// KnowledgeSyncReport is how Obsidian Sync, run by Legato, stands (LEG-848):
// the switch from the live settings, the rest from the knowledge_sync row,
// stopped before any process has written it. RetryOffered says whether the
// state waits for Try again.
//
// LEG-849: Vault is knowledge.obsidian.vault as typed, what a confirmation
// saves; Duplicate is another sync as the row stores it; NeedsConfirmation
// says whether the card asks the operator to confirm the desktop app, in
// the state needs_confirmation or while ob runs, with Known the installs
// and vaults it names (read from the app now, empty otherwise).
type KnowledgeSyncReport struct {
	Enabled           bool
	State             string
	Detail            string
	Since             *time.Time
	LastSyncedAt      *time.Time
	RetryOffered      bool
	Vault             string
	Duplicate         *store.KnowledgeSyncDuplicate
	NeedsConfirmation bool
	Known             []KnowledgeSyncKnown
}

// HealthReport is Health with the scan record of its root. With no driver
// or no vault there is no root, and no scan is read.
func (s *KnowledgeService) HealthReport(ctx context.Context) (KnowledgeHealthReport, error) {
	report := KnowledgeHealthReport{KnowledgeHealth: s.Health(ctx)}
	sync, err := s.syncReport(ctx)
	if err != nil {
		return KnowledgeHealthReport{}, err
	}
	report.Sync = sync
	report.Ob = s.obReport(ctx, sync.Enabled)
	if report.Root == "" {
		return report, nil
	}
	rec, err := s.db.KnowledgeScanByRoot(ctx, report.Root)
	if err != nil {
		return KnowledgeHealthReport{}, fmt.Errorf("read the scan of %s: %w", report.Root, err)
	}
	report.LastScanAt, report.UnavailableSince = rec.LastScanAt, rec.UnavailableSince
	if rec.LastScanAt != nil {
		report.PageCount, report.Conflicted = &rec.PageCount, &rec.Conflicted
	}
	if rec.Error != "" {
		report.ScanError = &rec.Error
	}
	return report, nil
}

// syncReport reads Obsidian Sync's state. A configuration that cannot be
// read leaves the switch off; Health says why.
func (s *KnowledgeService) syncReport(ctx context.Context) (KnowledgeSyncReport, error) {
	rec, err := s.db.KnowledgeSync(ctx)
	if err != nil {
		return KnowledgeSyncReport{}, fmt.Errorf("read Obsidian Sync's state: %w", err)
	}
	report := KnowledgeSyncReport{
		State: rec.State, Detail: rec.Detail, Since: rec.Since, LastSyncedAt: rec.LastSyncedAt,
		RetryOffered: KnowledgeSyncWaitsForRetry(rec), Duplicate: rec.Duplicate, Known: []KnowledgeSyncKnown{},
	}
	if report.State == "" {
		report.State = KnowledgeSyncStopped
	}
	// codeeval-ignore lost-errors/error-to-success: the report's Health already says the configuration cannot be read, with its error; the switch is shown off meanwhile.
	if cfg, err := s.settings.Effective(ctx); err == nil {
		o := cfg.Knowledge.Obsidian
		report.Enabled, report.Vault = o.RunSync, o.Vault
		s.askConfirmation(&report, o)
	}
	return report, nil
}

// askConfirmation fills NeedsConfirmation and Known: in the state
// needs_confirmation, or while ob runs on a vault the app knows, until the
// operator confirms the vault as typed now. A host that cannot be asked
// names nothing; the supervisor refuses to start on it.
func (s *KnowledgeService) askConfirmation(report *KnowledgeSyncReport, o config.KnowledgeObsidianConfig) {
	waiting := report.State == KnowledgeSyncNeedsConfirmation
	up := report.Enabled && (report.State == KnowledgeSyncRunning || report.State == KnowledgeSyncSynced)
	if KnowledgeDesktopConfirmed(o) || o.Vault == "" || (!waiting && !up) {
		return
	}
	if s.opts.DesktopApps != nil {
		// codeeval-ignore lost-errors/error-to-success: an error listing the installs is the supervisor's another_sync (kind unsupported), which refuses the start; the card has nothing to name for it.
		if apps, err := s.opts.DesktopApps(); err == nil {
			report.Known = desktopSyncs(expandHome(o.Vault), apps, nil, s.opts.Now()).known
		}
	}
	report.NeedsConfirmation = waiting || len(report.Known) > 0
}

// RetrySync asks the process that runs ob to try again (Try again); it acts
// within one tick, or clears the request when the state waits for none.
func (s *KnowledgeService) RetrySync(ctx context.Context) error {
	return s.db.RequestKnowledgeSyncRetry(ctx, s.opts.Now())
}
