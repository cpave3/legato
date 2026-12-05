package obsidianvault_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/cpave3/legato/internal/engine/obsidianvault"
)

func TestReplaceWritesOverTheVersionItWasGiven(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "")
	path := write(t, root, "Notes/Page.md", "old")
	chmod(t, path, 0o600)

	w, err := v.Replace("notes/page", []byte("new"), sha("old"))
	if err != nil {
		t.Fatal(err)
	}
	if w.Path != "Notes/Page.md" || w.Version != sha("new") {
		t.Fatalf("Replace = %+v", w)
	}
	if got := readFile(t, path); got != "new" {
		t.Fatalf("on disk %q", got)
	}
	if got := mode(t, path); got != 0o600 {
		t.Fatalf("mode %o, want the page's own 600", got)
	}
	page, err := v.Read(w.Path)
	if err != nil || page.Key != w.Key {
		t.Fatalf("Read after Replace = %+v, %v; Replace gave %+v", page, err, w)
	}
	if got := tree(t, root); !slices.Equal(got, []string{"Notes", "Notes/Page.md"}) {
		t.Fatalf("tree %v", got)
	}
}

func TestReplaceOfAChangedPageIsAConflict(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "")
	path := write(t, root, cafeNFD+".md", "edited elsewhere")

	_, err := v.Replace(cafeNFC, []byte("mine"), sha("what I read"))
	var conflict *obsidianvault.ConflictError
	if !errors.As(err, &conflict) || conflict.Version != sha("edited elsewhere") || string(conflict.Bytes) != "edited elsewhere" {
		t.Fatalf("Replace = %v, want ConflictError with the current page", err)
	}
	if got := readFile(t, path); got != "edited elsewhere" {
		t.Fatalf("on disk %q", got)
	}
	if got := tree(t, root); !slices.Equal(got, []string{cafeNFD + ".md"}) {
		t.Fatalf("tree %v", got)
	}
}

func TestReplaceOfWhatIsNotAPageIsNotFound(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "")
	write(t, root, "real.md", "x")
	symlink(t, filepath.Join(root, "real.md"), filepath.Join(root, "alias.md"))
	for _, in := range []string{"missing", "alias"} {
		if _, err := v.Replace(in, []byte("y"), sha("x")); !errors.Is(err, obsidianvault.ErrNotFound) {
			t.Errorf("Replace(%q) = %v, want ErrNotFound", in, err)
		}
	}
	if got := tree(t, root); !slices.Equal(got, []string{"alias.md", "real.md"}) {
		t.Fatalf("tree %v", got)
	}
	if got := readFile(t, filepath.Join(root, "real.md")); got != "x" {
		t.Fatalf("the link's target became %q", got)
	}
}

func TestReplaceRefusesContentOrAPageOverTheCap(t *testing.T) {
	t.Parallel()
	vault := t.TempDir()
	write(t, vault, "small.md", "1")
	write(t, vault, "big.md", "12345")
	v := obsidianvault.New(vault, "", obsidianvault.Options{MaxBytes: 4})
	var tooLarge *obsidianvault.TooLargeError
	if _, err := v.Replace("small", []byte("12345"), sha("1")); !errors.As(err, &tooLarge) || tooLarge.Size != 5 {
		t.Errorf("Replace with big content = %v", err)
	}
	if _, err := v.Replace("big", []byte("1"), sha("other")); !errors.As(err, &tooLarge) || tooLarge.Size != 5 {
		t.Errorf("Replace of a big page = %v", err)
	}
}

func TestReplaceInARootItCannotWrite(t *testing.T) {
	t.Parallel()
	skipAsRoot(t)
	v, root := newVault(t, "Legato")
	write(t, root, "page.md", "x")
	chmod(t, root, 0o555)
	t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
	_, err := v.Replace("page", []byte("y"), sha("x"))
	var rootErr *obsidianvault.RootError
	if !errors.As(err, &rootErr) || rootErr.State != obsidianvault.StateNotWritable {
		t.Fatalf("Replace = %v, want not_writable", err)
	}
}
