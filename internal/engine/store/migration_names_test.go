package store

import (
	"context"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// withMigrations makes this binary's migrations the numbered ones and added
// (file name to SQL), read and ordered as the embedded ones are: a build of a
// branch that adds them. The embedded timestamped migrations are left out, so
// these tests do not depend on them. Not parallel: it swaps the package's
// migrations.
func withMigrations(t *testing.T, added map[string]string) {
	t.Helper()
	files := fstest.MapFS{}
	for _, name := range numberedMigrationNames(t) {
		data, err := migrationsFS.ReadFile("migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		files["migrations/"+name] = &fstest.MapFile{Data: data}
	}
	for name, sql := range added {
		files["migrations/"+name] = &fstest.MapFile{Data: []byte(sql)}
	}
	useMigrationFiles(t, files)
}

func useMigrationFiles(t *testing.T, files fs.FS) {
	t.Helper()
	oldFiles, oldNames := migrationFiles, migrations
	migrationFiles, migrations = files, migrationNames(files)
	t.Cleanup(func() { migrationFiles, migrations = oldFiles, oldNames })
}

// numberedMigrationNames are the frozen migrations, in ledger order, from
// the manifest CI checks the files against.
func numberedMigrationNames(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile("testdata/numbered_migrations.sha256")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for line := range strings.Lines(string(data)) {
		_, name, ok := strings.Cut(strings.TrimSpace(line), "  ")
		if !ok {
			t.Fatalf("bad manifest line %q", line)
		}
		names = append(names, name)
	}
	return names
}

// cutOverDatabase is a database as a build with only the numbered
// migrations left it.
func cutOverDatabase(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cut-over.db")
	withMigrations(t, nil)
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	return path
}

const (
	branchA = "20261201T090000_branch_a.sql"
	branchB = "20261202T090000_branch_b.sql"
)

var branchSQL = map[string]string{
	branchA: "CREATE TABLE branch_a (id INTEGER);",
	branchB: "CREATE TABLE branch_b (id INTEGER);",
}

func branchMigrations(names ...string) map[string]string {
	added := map[string]string{}
	for _, name := range names {
		added[name] = branchSQL[name]
	}
	return added
}

func tableExists(t *testing.T, s *Store, table string) bool {
	t.Helper()
	var n int
	if err := s.db.Get(&n, `SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table); err != nil {
		t.Fatal(err)
	}
	return n == 1
}

// pendingAt is what opening the database at path without migrating it finds
// pending.
func pendingAt(t *testing.T, path string) []string {
	t.Helper()
	u, err := OpenWithoutMigrating(Options{Path: path})
	if err != nil {
		t.Fatalf("opening without migrating: %v", err)
	}
	defer u.Close()
	pending, err := u.Pending(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return pending
}

// Two branches each add a migration; whichever merges second, every
// database ends with both, applied once each.
func TestBranchesMigrationsMergeInEitherOrder(t *testing.T) {
	cases := []struct {
		name          string
		first, second string
	}{
		{"the earlier one merges first", branchA, branchB},
		{"the later one merges first", branchB, branchA},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			path := cutOverDatabase(t)
			numbered := len(numberedMigrationNames(t))

			withMigrations(t, branchMigrations(c.first))
			s, err := New(path)
			if err != nil {
				t.Fatalf("a build with the first branch: %v", err)
			}
			s.Close()

			withMigrations(t, branchMigrations(branchA, branchB))
			if got := pendingAt(t, path); strings.Join(got, ",") != c.second {
				t.Fatalf("pending = %v, want %s", got, c.second)
			}
			s, err = New(path)
			if err != nil {
				t.Fatalf("a build with both: %v", err)
			}
			defer s.Close()
			if !tableExists(t, s, "branch_a") || !tableExists(t, s, "branch_b") {
				t.Fatal("a branch's migration was not applied")
			}
			if got := strings.Join(ledgerNames(t, s)[numbered:], ","); got != c.first+","+c.second {
				t.Fatalf("ledger after the numbered rows = %s, want the order applied", got)
			}
			status, err := s.SchemaStatus(context.Background())
			if err != nil || status.Current != numbered+2 || status.Newer() {
				t.Fatalf("schema status = %+v, %v", status, err)
			}
			if got := pendingAt(t, path); len(got) != 0 {
				t.Fatalf("pending after both = %v", got)
			}
		})
	}
}

func TestAFreshDatabaseAppliesEveryMigrationInOrder(t *testing.T) {
	withMigrations(t, branchMigrations(branchB, branchA))
	s, err := New(filepath.Join(t.TempDir(), "fresh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	want := append(numberedMigrationNames(t), branchA, branchB)
	if got := ledgerNames(t, s); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("ledger = %v\nwant %v", got, want)
	}
	if !tableExists(t, s, "branch_a") || !tableExists(t, s, "branch_b") {
		t.Fatal("a timestamped migration was not applied")
	}
}

// A database a build migrated with a migration this binary lacks is refused
// though both know as many, rather than run on an unknown schema.
func TestABinaryRefusesATimestampedMigrationItDoesNotKnow(t *testing.T) {
	path := cutOverDatabase(t)
	withMigrations(t, branchMigrations(branchA))
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()

	withMigrations(t, branchMigrations(branchB))
	if s, err := New(path); err == nil {
		s.Close()
		t.Fatal("an unknown migration was accepted")
	} else if !strings.Contains(err.Error(), branchA) || !strings.Contains(err.Error(), "does not know") {
		t.Fatalf("error = %v, want one naming %s", err, branchA)
	}
}

// Version 182 in user_version says nothing about which timestamped
// migrations ran, so a database without a ledger cannot claim it.
func TestAUserVersionPastTheNumberedMigrationsNeedsALedger(t *testing.T) {
	path := filepath.Join(t.TempDir(), "no-ledger.db")
	db := rawDB(t, path)
	if _, err := db.Exec("PRAGMA user_version = " + migrationVersionString(len(numberedMigrationNames(t))+1)); err != nil {
		t.Fatal(err)
	}
	db.Close()
	withMigrations(t, branchMigrations(branchA, branchB))
	if s, err := New(path); err == nil {
		s.Close()
		t.Fatal("a ledgerless database past the numbered migrations was accepted")
	} else if !strings.Contains(err.Error(), "no migration ledger") {
		t.Fatalf("error = %v", err)
	}
}

// A backup is named for the newest pending migration, whichever order its
// branch merged in.
func TestBackupIsNamedForATimestampedMigration(t *testing.T) {
	path := cutOverDatabase(t)
	withMigrations(t, branchMigrations(branchB))
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()

	withMigrations(t, branchMigrations(branchA, branchB))
	u, err := OpenWithoutMigrating(Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	got, err := u.Backup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want := path + ".before-20261201T090000_branch_a"; got != want {
		t.Fatalf("backup = %s, want %s", got, want)
	}
	if _, err := os.Stat(got); err != nil {
		t.Fatal(err)
	}
}

// builtLedger is the ledger a build of main at 5a221831 wrote into a new
// database: every numbered migration, 180 the last, the number 178 twice. It
// is the operator's ledger at the cut-over. v0.32.0, v0.32.1 and v0.33.0
// wrote its first 166, 170 and 176 rows (dumped from each and compared).
func builtLedger(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile("testdata/ledger_main_180.tsv")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for line := range strings.Lines(string(data)) {
		_, name, _ := strings.Cut(strings.TrimSpace(line), "\t")
		names = append(names, name)
	}
	return names
}

// An older database gets what it lacks and no migration it has runs again.
func TestAnOlderBuildsDatabaseGetsOnlyWhatItLacks(t *testing.T) {
	for _, c := range []struct {
		build string
		rows  int
	}{
		{"v0.32.0", 166}, {"v0.32.1", 170}, {"v0.33.0", 176}, {"main with both 178s", 181},
	} {
		t.Run(c.build, func(t *testing.T) {
			built := builtLedger(t)[:c.rows]
			path := filepath.Join(t.TempDir(), "older.db")
			all := migrations
			migrations = built
			s, err := New(path)
			migrations = all
			if err != nil {
				t.Fatalf("opening as %s: %v", c.build, err)
			}
			// A migration that ran again would get a new time.
			if _, err := s.db.Exec(`UPDATE schema_migrations SET applied_at = '2026-11-29 00:00:00'`); err != nil {
				t.Fatal(err)
			}
			s.Close()

			withMigrations(t, branchMigrations(branchA, branchB))
			want := append(append([]string{}, numberedMigrationNames(t)[c.rows:]...), branchA, branchB)
			if got := pendingAt(t, path); strings.Join(got, ",") != strings.Join(want, ",") {
				t.Fatalf("pending = %v, want %v", got, want)
			}
			s, err = New(path)
			if err != nil {
				t.Fatalf("opening a %s database: %v", c.build, err)
			}
			defer s.Close()
			rows, err := readLedger(s.db)
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) != len(migrations) {
				t.Fatalf("ledger has %d rows, want %d", len(rows), len(migrations))
			}
			for i, name := range built {
				if rows[i].Version != i+1 || rows[i].Name != name || rows[i].AppliedAt != "2026-11-29 00:00:00" {
					t.Fatalf("row %d changed: %+v, want %s untouched", i+1, rows[i], name)
				}
			}
		})
	}
}

// The numbered migrations are frozen: each is the file a database already
// recorded at its position. A new migration has a timestamp (task migration).
func TestTheNumberedMigrationsAreFrozen(t *testing.T) {
	t.Parallel()
	frozen := numberedMigrationNames(t)
	if strings.Join(builtLedger(t), ",") != strings.Join(frozen, ",") {
		t.Error("the manifest is not the ledger a build of main wrote at the cut-over")
	}
	var numbered []string
	for _, name := range migrationNames(migrationsFS) {
		if !timestampedMigration(name) {
			numbered = append(numbered, name)
		}
	}
	extra := map[string]bool{}
	for _, name := range numbered {
		extra[name] = true
	}
	for _, name := range frozen {
		delete(extra, name)
	}
	for name := range maps.Keys(extra) {
		t.Errorf("migration %s is not named by a timestamp: make it with `task migration NAME=…`", name)
	}
	if len(extra) == 0 && strings.Join(numbered, ",") != strings.Join(frozen, ",") {
		t.Errorf("numbered migrations = %v\nwant the frozen %v", numbered, frozen)
	}
}
