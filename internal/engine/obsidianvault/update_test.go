package obsidianvault_test

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/cpave3/legato/internal/engine/obsidianvault"
)

func appending(line string) func([]byte) ([]byte, error) {
	return func(current []byte) ([]byte, error) {
		return append(append([]byte(nil), current...), line...), nil
	}
}

func TestUpdateAppendsToThePage(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "")
	path := write(t, root, "Log.md", "one\n")
	before, w, err := v.Update("log", appending("two\n"))
	if err != nil {
		t.Fatal(err)
	}
	if before != sha("one\n") || w.Path != "Log.md" || w.Version != sha("one\ntwo\n") {
		t.Fatalf("Update = %q, %+v", before, w)
	}
	if got := readFile(t, path); got != "one\ntwo\n" {
		t.Fatalf("on disk %q", got)
	}
}

func TestUpdateOfAMissingPageCreatesNothing(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "")
	called := false
	_, _, err := v.Update("Notes/missing", func(b []byte) ([]byte, error) {
		called = true
		return b, nil
	})
	if !errors.Is(err, obsidianvault.ErrNotFound) || called {
		t.Fatalf("Update = %v (fn called: %v), want ErrNotFound", err, called)
	}
	if got := tree(t, root); len(got) != 0 {
		t.Fatalf("Update made %v", got)
	}
}

func TestUpdateReturnsTheFunctionsErrorAndWritesNothing(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "")
	path := write(t, root, "page.md", "x")
	refused := errors.New("refused")
	if _, _, err := v.Update("page", func([]byte) ([]byte, error) { return nil, refused }); err != refused {
		t.Fatalf("Update = %v, want the function's error", err)
	}
	if got := readFile(t, path); got != "x" {
		t.Fatalf("on disk %q", got)
	}
}

func TestUpdateTriesAgainOnTheNewBytesWhenThePageChanges(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "")
	path := write(t, root, "page.md", "a\n")
	var seen []string
	before, w, err := v.Update("page", func(current []byte) ([]byte, error) {
		seen = append(seen, string(current))
		if len(seen) == 1 { // someone else appends while we work
			if err := os.WriteFile(path, []byte("a\nb\n"), 0o644); err != nil {
				return nil, err
			}
		}
		return append(append([]byte(nil), current...), "c\n"...), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(seen, []string{"a\n", "a\nb\n"}) || before != sha("a\nb\n") || w.Version != sha("a\nb\nc\n") {
		t.Fatalf("seen %q, before %s, written %+v", seen, before, w)
	}
	if got := readFile(t, path); got != "a\nb\nc\n" {
		t.Fatalf("on disk %q", got)
	}
}

func TestUpdateGivesUpAfterThreeAttempts(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "")
	path := write(t, root, "page.md", "0")
	calls := 0
	_, _, err := v.Update("page", func(current []byte) ([]byte, error) {
		calls++
		if err := os.WriteFile(path, []byte(fmt.Sprint(calls)), 0o644); err != nil {
			return nil, err
		}
		return []byte("mine"), nil
	})
	var conflict *obsidianvault.ConflictError
	if !errors.As(err, &conflict) || calls != 3 || string(conflict.Bytes) != "3" || conflict.Version != sha("3") {
		t.Fatalf("Update = %v after %d calls, want ConflictError with \"3\" after 3", err, calls)
	}
	if got := readFile(t, path); got != "3" {
		t.Fatalf("on disk %q", got)
	}
}
