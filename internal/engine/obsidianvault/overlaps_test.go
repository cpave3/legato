package obsidianvault_test

import (
	"path/filepath"
	"runtime"
	"testing"

	"github.com/cpave3/legato/internal/engine/obsidianvault"
)

// linkedHome is /var/home/x/vault with /home a link to /var/home, as on
// Fedora Atomic, under a temporary folder.
func linkedHome(t *testing.T) (root string) {
	t.Helper()
	root = t.TempDir()
	mkdir(t, root, "var/home/x/vault/Notes")
	symlink(t, filepath.Join(root, "var/home"), filepath.Join(root, "home"))
	return root
}

func TestOverlaps(t *testing.T) {
	t.Parallel()
	root := linkedHome(t)
	at := func(rel string) string { return filepath.Join(root, filepath.FromSlash(rel)) }
	for _, tc := range []struct {
		name string
		a, b string
		want bool
	}{
		{"the same folder", at("var/home/x/vault"), at("var/home/x/vault"), true},
		{"through a link", at("home/x/vault"), at("var/home/x/vault"), true},
		{"a vault holding the root", at("home/x/vault"), at("var/home/x/vault/Notes"), true},
		{"a vault inside the root", at("var/home/x/vault/Notes"), at("home/x/vault"), true},
		{"a missing path inside", at("home/x/vault/gone/deeper"), at("var/home/x/vault"), true},
		{"two missing paths through a link", at("home/x/old"), at("var/home/x/old/sub"), true},
		{"siblings", at("var/home/x/vault"), at("var/home/x/other"), false},
		{"a name that only starts the same", at("var/home/x/vault"), at("var/home/x/vault2"), false},
		{"a relative path cannot tell", "vault", at("var/home/x/other"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := obsidianvault.Overlaps(tc.a, tc.b); got != tc.want {
				t.Fatalf("Overlaps(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

func TestOverlapsCannotTellThroughALinkLoop(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	symlink(t, filepath.Join(root, "b"), filepath.Join(root, "a"))
	symlink(t, filepath.Join(root, "a"), filepath.Join(root, "b"))
	other := mkdir(t, root, "other")
	if !obsidianvault.Overlaps(filepath.Join(root, "a", "vault"), other) {
		t.Fatal("a path that cannot be resolved must count as overlapping")
	}
}

func TestOverlapsIgnoresCaseOnlyOnDarwin(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	a := filepath.Join(root, "Vault")
	b := filepath.Join(root, "vault", "Sub")
	want := runtime.GOOS == "darwin"
	if got := obsidianvault.Overlaps(a, b); got != want {
		t.Fatalf("Overlaps(%q, %q) = %v on %s", a, b, got, runtime.GOOS)
	}
}

func TestFoldEqual(t *testing.T) {
	t.Parallel()
	nfd := "Cafe\u0301" // a combining accent, as macOS stores it
	for _, tc := range []struct {
		a, b string
		fold bool
		want bool
	}{
		{"Notes", "Notes", false, true},
		{"Notes", "notes", false, false},
		{"Notes", "notes", true, true},
		{nfd, "café", true, true},
		{nfd, "Café", false, false},
		{"Notes", "Note", true, false},
	} {
		if got := obsidianvault.FoldEqual(tc.a, tc.b, tc.fold); got != tc.want {
			t.Errorf("foldEqual(%q, %q, %v) = %v, want %v", tc.a, tc.b, tc.fold, got, tc.want)
		}
	}
}
