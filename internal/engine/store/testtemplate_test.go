package store

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// This package's tests cannot use internal/storetest (it imports this
// package), so they keep a template of their own, as it does: migrated
// once in TestMain, copied for each test. Tests of the migrations
// themselves open their files with New and so run the real path.

var testTemplate string

func TestMain(m *testing.M) {
	os.Exit(runWithTemplate(m.Run))
}

func runWithTemplate(run func() int) int {
	dir, err := os.MkdirTemp("", "legato-store-template-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "template.db")
	s, err := New(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "migrating the test template:", err)
		return 1
	}
	if err := s.Close(); err != nil {
		fmt.Fprintln(os.Stderr, "closing the test template:", err)
		return 1
	}
	if _, err := os.Stat(path + "-wal"); err == nil {
		fmt.Fprintln(os.Stderr, "the test template left a -wal file after Close; copy it with VACUUM INTO instead")
		return 1
	}
	testTemplate = path
	return run()
}

// testStorePath copies the migrated template into a fresh temporary folder.
func testStorePath(t testing.TB) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	src, err := os.Open(testTemplate)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		t.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTheTestTemplateIsFullyMigrated(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	var rows int
	if err := s.db.Get(&rows, `SELECT count(*) FROM schema_migrations`); err != nil {
		t.Fatal(err)
	}
	if rows != SupportedSchema() {
		t.Fatalf("template ledger has %d rows, want %d", rows, SupportedSchema())
	}
}
