package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// migrationRepo is a Git repository with the migration scripts, two numbered
// migrations in the manifest and one timestamped migration, all on main.
type migrationRepo struct {
	t   *testing.T
	dir string
}

const (
	migrationsDir    = "internal/engine/store/migrations"
	numberedManifest = "internal/engine/store/testdata/numbered_migrations.sha256"
	shippedMigration = "20261201T090000_shipped.sql"
)

func newMigrationRepo(t *testing.T) migrationRepo {
	t.Helper()
	r := migrationRepo{t, t.TempDir()}
	for _, script := range []string{"migrations-check.sh", "new-migration.sh"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "scripts", script))
		if err != nil {
			t.Fatal(err)
		}
		r.write("scripts/"+script, string(data))
	}
	r.migration("001_init.sql", "CREATE TABLE a (id INTEGER);\n")
	r.migration("002_more.sql", "CREATE TABLE b (id INTEGER);\n")
	r.run("sh", "-c", "cd "+migrationsDir+" && sha256sum *.sql > ../testdata/numbered_migrations.sha256")
	r.migration(shippedMigration, "CREATE TABLE c (id INTEGER);\n")
	r.run("git", "init", "-q", "-b", "main")
	r.commit("main")
	r.run("git", "checkout", "-q", "-b", "branch")
	return r
}

func (r migrationRepo) write(path, content string) {
	r.t.Helper()
	full := filepath.Join(r.dir, path)
	for _, dir := range []string{filepath.Dir(full), filepath.Join(r.dir, filepath.Dir(numberedManifest))} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			r.t.Fatal(err)
		}
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r migrationRepo) migration(name, sql string) {
	r.t.Helper()
	r.write(migrationsDir+"/"+name, sql)
}

func (r migrationRepo) exec(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = r.dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (r migrationRepo) run(name string, args ...string) {
	r.t.Helper()
	if out, err := r.exec(name, args...); err != nil {
		r.t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
}

func (r migrationRepo) commit(message string) {
	r.t.Helper()
	r.run("git", "add", "-A")
	r.run("git", "commit", "-qm", message)
}

func (r migrationRepo) check() (string, error) {
	return r.exec("bash", "scripts/migrations-check.sh", "main")
}

// scripts/migrations-check.sh is how CI (the job migrations) keeps a database
// that ran one build's migrations openable by the next.
func TestMigrationsCheck(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		change  func(migrationRepo)
		refused []string // what the output must say; none when it passes
	}{
		{"nothing new", func(r migrationRepo) {}, nil},
		{"a timestamped migration", func(r migrationRepo) {
			r.migration("20261202T090000_mine.sql", "SELECT 1;\n")
		}, nil},
		{"a timestamped migration older than one on main", func(r migrationRepo) {
			r.migration("20261130T090000_late_merge.sql", "SELECT 1;\n")
		}, nil},
		{"two migrations made in the same second", func(r migrationRepo) {
			r.migration("20261202T090000_one.sql", "SELECT 1;\n")
			r.migration("20261202T090000_two.sql", "SELECT 1;\n")
		}, nil},
		{"one of its own edited again", func(r migrationRepo) {
			r.migration("20261202T090000_mine.sql", "SELECT 1;\n")
			r.commit("mine")
			r.migration("20261202T090000_mine.sql", "SELECT 2;\n")
		}, nil},
		{"main moved on", func(r migrationRepo) {
			r.run("git", "checkout", "-q", "main")
			r.migration("20261203T090000_theirs.sql", "SELECT 1;\n")
			r.commit("theirs")
			r.run("git", "checkout", "-q", "branch")
		}, nil},
		{"a new numbered migration", func(r migrationRepo) {
			r.migration("003_next.sql", "SELECT 1;\n")
		}, []string{"003_next.sql", "task migration"}},
		{"a new migration with a number in use", func(r migrationRepo) {
			r.migration("002_other.sql", "SELECT 1;\n")
		}, []string{"002_other.sql", "task migration"}},
		{"a timestamp that is no time", func(r migrationRepo) {
			r.migration("20261332T990000_bad.sql", "SELECT 1;\n")
		}, []string{"20261332T990000_bad.sql", "task migration"}},
		{"a timestamp without its seconds", func(r migrationRepo) {
			r.migration("20261202T0900_bad.sql", "SELECT 1;\n")
		}, []string{"20261202T0900_bad.sql", "task migration"}},
		{"a name another timestamped migration has", func(r migrationRepo) {
			r.migration("20261202T090000_shipped.sql", "SELECT 1;\n")
		}, []string{"20261202T090000_shipped.sql", shippedMigration, "share the name"}},
		{"a name a numbered migration has", func(r migrationRepo) {
			r.migration("20261202T090000_more.sql", "SELECT 1;\n")
		}, []string{"20261202T090000_more.sql", "002_more.sql", "share the name"}},
		{"a shipped migration edited", func(r migrationRepo) {
			r.migration(shippedMigration, "CREATE TABLE d (id INTEGER);\n")
		}, []string{shippedMigration, "edited"}},
		{"a shipped migration renamed", func(r migrationRepo) {
			r.run("git", "mv", migrationsDir+"/"+shippedMigration, migrationsDir+"/20261202T090000_renamed.sql")
		}, []string{shippedMigration, "removed"}},
		{"a numbered migration edited, and its manifest line with it", func(r migrationRepo) {
			r.migration("002_more.sql", "SELECT 1;\n")
			r.run("sh", "-c", "cd "+migrationsDir+" && sha256sum 00*.sql > ../testdata/numbered_migrations.sha256")
		}, []string{"002_more.sql", "edited"}},
		{"a numbered migration added, and its manifest line with it", func(r migrationRepo) {
			r.migration("003_next.sql", "SELECT 1;\n")
			r.run("sh", "-c", "cd "+migrationsDir+" && sha256sum 00*.sql > ../testdata/numbered_migrations.sha256")
		}, []string{"numbered_migrations.sha256", "frozen"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newMigrationRepo(t)
			c.change(r)
			out, err := r.check()
			if len(c.refused) == 0 {
				if err != nil {
					t.Fatalf("want a pass, got %v:\n%s", err, out)
				}
				return
			}
			if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 {
				t.Fatalf("want exit 1, got %v:\n%s", err, out)
			}
			for _, want := range c.refused {
				if !strings.Contains(out, want) {
					t.Errorf("output does not say %q:\n%s", want, out)
				}
			}
		})
	}
}

// On a push to main only the latest release is compared, which may lack
// numbered migrations that were on main when they were frozen.
func TestMigrationsCheckPassesNumberedMigrationsNewerThanTheRef(t *testing.T) {
	t.Parallel()
	r := newMigrationRepo(t)
	r.run("git", "checkout", "-q", "--orphan", "older")
	r.run("git", "rm", "-q", "--cached", "-r", ".")
	r.run("git", "add", migrationsDir+"/001_init.sql")
	r.run("git", "commit", "-qm", "v0.1.0")
	r.run("git", "tag", "v0.1.0")
	r.commit("the rest")
	if out, err := r.exec("bash", "scripts/migrations-check.sh", "v0.1.0"); err != nil {
		t.Fatalf("want a pass, got %v:\n%s", err, out)
	}
}

func TestMigrationsCheckRefusesNoArgumentsAndUnknownRefs(t *testing.T) {
	t.Parallel()
	r := newMigrationRepo(t)
	for _, args := range [][]string{nil, {"no-such-ref"}} {
		out, err := r.exec("bash", append([]string{"scripts/migrations-check.sh"}, args...)...)
		if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 2 {
			t.Errorf("%v: want exit 2, got %v: %s", args, err, out)
		}
	}
}

// scripts/new-migration.sh (task migration) names the file, so nobody picks
// a number.
func TestNewMigrationMakesAFileTheCheckPasses(t *testing.T) {
	t.Parallel()
	r := newMigrationRepo(t)
	out, err := r.exec("bash", "scripts/new-migration.sh", "review_loop_draft")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	path := strings.TrimSpace(out)
	if !regexp.MustCompile(`^` + migrationsDir + `/[0-9]{8}T[0-9]{6}_review_loop_draft\.sql$`).MatchString(path) {
		t.Fatalf("made %q", path)
	}
	if _, err := os.Stat(filepath.Join(r.dir, path)); err != nil {
		t.Fatal(err)
	}
	if out, err := r.check(); err != nil {
		t.Fatalf("the check refused it: %v\n%s", err, out)
	}
}

func TestNewMigrationRefusesABadOrTakenName(t *testing.T) {
	t.Parallel()
	r := newMigrationRepo(t)
	for _, name := range []string{"", "Review-Loop", "../x", "shipped", "more"} {
		if out, err := r.exec("bash", "scripts/new-migration.sh", name); err == nil {
			t.Errorf("%q was accepted: %s", name, out)
		}
	}
	entries, err := os.ReadDir(filepath.Join(r.dir, migrationsDir))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Errorf("a refused name left a file: %v", entries)
	}
}
