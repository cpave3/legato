package storetest_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

func TestMain(m *testing.M) {
	os.Exit(storetest.Run(m.Run))
}

func TestACopyIsFullyMigrated(t *testing.T) {
	t.Parallel()
	s := storetest.New(t)
	status, err := s.SchemaStatus(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if status.Current != store.SupportedSchema() || status.Supported != store.SupportedSchema() {
		t.Fatalf("schema = %+v, want every one of the %d migrations", status, store.SupportedSchema())
	}
}

func TestACopyHasNothingPending(t *testing.T) {
	t.Parallel()
	u, err := store.OpenWithoutMigrating(store.Options{Path: storetest.Path(t)})
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	pending, err := u.Pending(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 0 {
		t.Fatalf("pending migrations on a copy: %v", pending)
	}
}

func TestCopiesAreIndependent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	a, b := storetest.New(t), storetest.New(t)
	if err := a.CreateTask(ctx, store.Task{ID: "only-in-a", Title: "A", Status: "Backlog"}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.GetTask(ctx, "only-in-a"); err == nil {
		t.Fatal("a task written to one copy is seen in another")
	}
}

func TestCopyToMakesFoldersAndRefusesAnExistingFile(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "a", "b", "legato.db")
	storetest.CopyTo(t, path)
	if info, err := os.Stat(path); err != nil || info.Size() == 0 {
		t.Fatalf("copy at %s: %v", path, err)
	}
	fake := &recorder{TB: t}
	func() {
		// codeeval-ignore lost-errors/empty-handler: the fake's Fatal stops CopyTo by panicking; the test reads fake.failed below, which is what it checks
		defer func() { recover() }()
		storetest.CopyTo(fake, path)
	}()
	if !fake.failed {
		t.Fatal("CopyTo over an existing file did not fail")
	}
}

func TestPathIsInTheTestsTempDir(t *testing.T) {
	t.Parallel()
	path := storetest.Path(t)
	if filepath.Base(path) != "test.db" {
		t.Fatalf("path = %s", path)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestOpenReopensWhatIsThere(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "x.db")
	s, err := storetest.Open(t, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateTask(ctx, store.Task{ID: "kept", Title: "K", Status: "Backlog"}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = storetest.Open(t, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.GetTask(ctx, "kept"); err != nil {
		t.Fatalf("reopened database lost its task: %v", err)
	}
}

func TestManyCopiesAtOnce(t *testing.T) {
	t.Parallel()
	for i := 0; i < 8; i++ {
		t.Run("copy", func(t *testing.T) {
			t.Parallel()
			storetest.New(t)
		})
	}
}

// recorder notes a Fatal instead of ending the test.
type recorder struct {
	testing.TB
	failed bool
}

func (r *recorder) Helper() {}
func (r *recorder) Fatal(args ...any) {
	r.failed = true
	panic("fatal")
}
