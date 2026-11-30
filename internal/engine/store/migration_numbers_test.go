package store

import (
	"context"
	"strings"
	"testing"

	"github.com/jmoiron/sqlx"
)

// shippedDuplicateNumbers are migration numbers released with two files each.
// Their databases hold both, so they stay; no new number may join them. 163
// shipped twice in v0.32.1 (163_managed_hook_states, 163_native_security_
// incidents): the ledger keeps each migration's name by position, so
// renaming either would refuse every database that release migrated. 178
// merged twice on 2026-11-30 (178_pr_status from LEG-725 #504,
// 178_agent_sessions_turn_ended from LEG-727 #506); a build of main with both
// migrated the operator's instance before CI caught it, so they stay too.
var shippedDuplicateNumbers = map[string]bool{"120": true, "121": true, "163": true, "178": true}

// A migration's ledger row is its position among the sorted names, so two
// branches that each add migration N reorder the ledger of a database that ran
// one of them before the other merged (163 in LEG-686 and LEG-694).
func TestNoTwoMigrationsShareANumber(t *testing.T) {
	seen := map[string]string{}
	for _, name := range migrations {
		if timestampedMigration(name) {
			continue
		}
		number, _, _ := strings.Cut(name, "_")
		if other, ok := seen[number]; ok && !shippedDuplicateNumbers[number] {
			t.Errorf("migrations %s and %s share the number %s: give the newer one the next free number", other, name, number)
		}
		seen[number] = name
	}
}

// releasedMigrationOrder pins the migration names releases shipped, at their
// ledger positions: a database a release migrated holds exactly these rows,
// so renaming one of them makes every such database refuse to open.
var releasedMigrationOrder = map[int]string{
	// v0.32.0 and v0.32.1 shipped two 163s (LEG-686 and LEG-694).
	162: "163_managed_hook_states.sql",
	163: "163_native_security_incidents.sql",
	164: "164_native_bridge_registration.sql",
	165: "165_execution_managed_hooks.sql",
	166: "166_execution_managed_hooks_off.sql",
	// v0.32.1.
	167: "167_reeve_session_tier.sql",
	168: "168_review_briefs.sql",
	169: "169_review_loop_brief.sql",
	170: "170_review_brief_questions.sql",
}

func TestReleasedMigrationsKeepTheirLedgerPositions(t *testing.T) {
	for version, name := range releasedMigrationOrder {
		if version > len(migrations) || migrations[version-1] != name {
			got := ""
			if version <= len(migrations) {
				got = migrations[version-1]
			}
			t.Errorf("ledger version %d is %q, but a release shipped %q there: a database it migrated would be refused", version, got, name)
		}
	}
}

// liveLedgerRows is the tail of the operator's live ledger on 2026-11-29: rows
// 160–164 written by v0.32.x builds, 165–170 by a build of 26032012 (which
// renamed 163_managed_hook_states to 165 in its files but never rewrote this
// ledger). It is v0.32.1's order.
var liveLedgerRows = map[int]string{
	160: "161_handoff_accounts.sql",
	161: "162_usage_profile_scopes.sql",
	162: "163_managed_hook_states.sql",
	163: "163_native_security_incidents.sql",
	164: "164_native_bridge_registration.sql",
	165: "165_execution_managed_hooks.sql",
	166: "166_execution_managed_hooks_off.sql",
	167: "167_reeve_session_tier.sql",
	168: "168_review_briefs.sql",
	169: "169_review_loop_brief.sql",
	170: "170_review_brief_questions.sql",
}

func TestTheLiveLedgerOpensWithNothingPending(t *testing.T) {
	t.Parallel()
	path := testStorePath(t)
	// The template ledger holds every migration; write the live rows over it
	// and drop any this build has beyond 170, as the live database lacks them.
	db, err := sqlx.Open("sqlite", sqliteDSN(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM schema_migrations WHERE version > 170`); err != nil {
		t.Fatal(err)
	}
	for version, name := range liveLedgerRows {
		if _, err := db.Exec(`UPDATE schema_migrations SET name = ? WHERE version = ?`, name, version); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`PRAGMA user_version = 170`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	unmigrated, err := OpenWithoutMigrating(Options{Path: path})
	if err != nil {
		t.Fatalf("the live ledger was refused: %v", err)
	}
	pending, err := unmigrated.Pending(context.Background())
	unmigrated.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range pending {
		if version := migrationVersion(name); version <= 170 {
			t.Fatalf("the live ledger would re-run %s; pending %v", name, pending)
		}
	}

	// Booting migrates what this build has beyond 170 and leaves the live
	// rows as they were.
	s, err := New(path)
	if err != nil {
		t.Fatalf("booting on the live ledger: %v", err)
	}
	defer s.Close()
	var rows []struct {
		Version int    `db:"version"`
		Name    string `db:"name"`
	}
	if err := s.db.Select(&rows, `SELECT version, name FROM schema_migrations ORDER BY version`); err != nil {
		t.Fatal(err)
	}
	if len(rows) != len(migrations) {
		t.Fatalf("after boot the ledger has %d rows, want %d", len(rows), len(migrations))
	}
	for _, row := range rows {
		if want, ok := liveLedgerRows[row.Version]; ok && row.Name != want {
			t.Fatalf("after boot row %d is %q, want the live %q", row.Version, row.Name, want)
		}
	}
}

// migrationVersion is a migration's ledger version: its position, from 1.
func migrationVersion(name string) int {
	for i, m := range migrations {
		if m == name {
			return i + 1
		}
	}
	return 0
}
