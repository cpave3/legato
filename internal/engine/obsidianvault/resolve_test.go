package obsidianvault_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/cpave3/legato/internal/engine/obsidianvault"
)

const (
	cafeNFC = "Café"
	cafeNFD = "Café"
)

func TestResolveFindsTheRealSpelling(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "Legato")
	write(t, root, "Notes/Daily.md", "")
	write(t, root, "Upper.MD", "")
	write(t, root, cafeNFD+".md", "")

	for _, tc := range []struct{ in, want string }{
		{"Notes/Daily.md", "Notes/Daily.md"},
		{"Notes/Daily", "Notes/Daily.md"},
		{"notes/DAILY.md", "Notes/Daily.md"},
		{"upper", "Upper.MD"},
		{"upper.md", "Upper.MD"},
		{cafeNFC, cafeNFD + ".md"},
		{"café.md", cafeNFD + ".md"},
	} {
		got, err := v.Resolve(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("Resolve(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
}

func TestResolvePrefersTheExactSpelling(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "")
	write(t, root, "Foo.md", "")
	write(t, root, "foo.md", "")
	write(t, root, cafeNFC+".md", "")
	write(t, root, cafeNFD+".md", "")

	for _, tc := range []struct{ in, want string }{
		{"foo.md", "foo.md"},
		{"Foo", "Foo.md"},
		{cafeNFD, cafeNFC + ".md"}, // the input is normalised to NFC first
	} {
		got, err := v.Resolve(tc.in)
		if err != nil || got != tc.want {
			t.Errorf("Resolve(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
}

func TestResolveRefusesAnAmbiguousPath(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "")
	write(t, root, "Foo.md", "")
	write(t, root, "FOO.md", "")
	write(t, root, "Dir/a.md", "")
	write(t, root, "DIR/a.md", "")

	for _, tc := range []struct {
		in   string
		want []string
	}{
		{"foo.md", []string{"FOO.md", "Foo.md"}},
		{"dir/a.md", []string{"DIR", "Dir"}},
	} {
		_, err := v.Resolve(tc.in)
		var amb *obsidianvault.AmbiguousError
		if !errors.As(err, &amb) || !slices.Equal(amb.Paths, tc.want) {
			t.Errorf("Resolve(%q) = %v, want AmbiguousError %v", tc.in, err, tc.want)
		}
	}
}

func TestResolveTreatsLinksAndOtherEntriesAsNotThere(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "")
	write(t, root, "real/page.md", "")
	outside := write(t, t.TempDir(), "out.md", "secret")
	symlink(t, filepath.Join(root, "real"), filepath.Join(root, "linked"))
	symlink(t, filepath.Join(root, "real/page.md"), filepath.Join(root, "alias.md"))
	symlink(t, outside, filepath.Join(root, "out.md"))
	mkdir(t, root, "folder.md")

	for _, in := range []string{"linked/page.md", "alias.md", "out.md", "folder.md", "missing.md", "real/missing.md", "nope/page.md"} {
		if _, err := v.Resolve(in); !errors.Is(err, obsidianvault.ErrNotFound) {
			t.Errorf("Resolve(%q) = %v, want ErrNotFound", in, err)
		}
	}
}

func TestEveryOperationRefusesPathsOutsideTheRoot(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "Legato")
	write(t, filepath.Dir(root), "secret.md", "secret")
	write(t, root, ".obsidian/app.md", "")
	for _, in := range []string{"../secret.md", "/etc/passwd", "a//b.md", ".obsidian/app.md", "a/./b.md", "", "a/"} {
		_, err := v.Resolve(in)
		var name *obsidianvault.NameError
		if !errors.As(err, &name) || name.Rule != obsidianvault.RuleInvalidPath {
			t.Errorf("Resolve(%q) = %v, want invalid_path", in, err)
		}
	}
}

func TestResolveOfAMissingRootIsRootUnavailable(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "Legato")
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	_, err := v.Resolve("page.md")
	var rootErr *obsidianvault.RootError
	if !errors.Is(err, obsidianvault.ErrRootUnavailable) || !errors.As(err, &rootErr) || rootErr.State != obsidianvault.StateRootMissing {
		t.Fatalf("Resolve = %v, want root_missing", err)
	}
}
