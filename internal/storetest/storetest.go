// Package storetest gives tests a migrated Legato database without running
// every migration for each test. The first call migrates a template database
// once per test binary; each test then gets its own byte copy of it, which
// store.New opens with nothing left to migrate.
//
// It is for tests only (it imports testing). Tests of the migrations
// themselves (store.NewBefore, OpenWithoutMigrating, Pending, Backup, a
// seeded older schema) must keep opening their files with store.New, so
// they exercise the real path.
package storetest

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

var (
	once        sync.Once
	templateDir string
	template    string
	templateErr error
)

// Warm builds the template now. Call it from TestMain before m.Run: built
// later, inside a test, it could race with store.NewBefore, which changes
// the migrations store.New runs while it opens.
func Warm() error {
	once.Do(build)
	return templateErr
}

func build() {
	dir, err := os.MkdirTemp("", "legato-storetest-")
	if err != nil {
		templateErr = fmt.Errorf("storetest: template folder: %w", err)
		return
	}
	path := filepath.Join(dir, "template.db")
	s, err := store.New(path)
	if err != nil {
		os.RemoveAll(dir)
		templateErr = fmt.Errorf("storetest: migrating the template: %w", err)
		return
	}
	if err := s.Close(); err != nil {
		os.RemoveAll(dir)
		templateErr = fmt.Errorf("storetest: closing the template: %w", err)
		return
	}
	// Close checkpoints and removes the WAL once its last connection
	// goes, so the main file alone is the whole database. Should that
	// ever change, a plain copy would lose data: fail here instead.
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(path + suffix); err == nil {
			os.RemoveAll(dir)
			templateErr = fmt.Errorf("storetest: the template left %s behind after Close; copy it with VACUUM INTO instead", filepath.Base(path+suffix))
			return
		}
	}
	templateDir, template = dir, path
}

// Cleanup removes the template. Call it from TestMain after m.Run.
func Cleanup() {
	if templateDir != "" {
		os.RemoveAll(templateDir)
	}
}

// Run is TestMain's m.Run with the template built first and removed after.
func Run(run func() int) int {
	if err := Warm(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer Cleanup()
	return run()
}

// CopyTo copies the migrated template to path, creating its folder. It
// fails when path exists, so it never overwrites a database a test seeded.
func CopyTo(tb testing.TB, path string) {
	tb.Helper()
	if err := copyTemplate(path); err != nil {
		tb.Fatal(err)
	}
}

func copyTemplate(path string) error {
	if err := Warm(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("storetest: %w", err)
	}
	src, err := os.Open(template)
	if err != nil {
		return fmt.Errorf("storetest: %w", err)
	}
	defer src.Close()
	dst, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("storetest: %w", err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		return fmt.Errorf("storetest: copying the template: %w", err)
	}
	if err := dst.Close(); err != nil {
		return fmt.Errorf("storetest: %w", err)
	}
	return nil
}

// Path copies the template into a fresh tb.TempDir() and returns its path.
func Path(tb testing.TB) string {
	tb.Helper()
	path := filepath.Join(tb.TempDir(), "test.db")
	CopyTo(tb, path)
	return path
}

// Open is store.New(path) for a test: when nothing is at path yet, the
// template is copied there first, so nothing needs migrating. A database
// already at path (one reopened, or seeded by the test) is opened as it is.
// The caller closes the store, as with store.New.
func Open(tb testing.TB, path string) (*store.Store, error) {
	tb.Helper()
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := copyTemplate(path); err != nil {
			return nil, err
		}
	}
	return store.New(path)
}

// New opens a fresh copy of the template and closes it when the test ends.
func New(tb testing.TB) *store.Store {
	tb.Helper()
	s, err := store.New(Path(tb))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { s.Close() })
	return s
}
