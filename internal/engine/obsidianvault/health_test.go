package obsidianvault_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/cpave3/legato/internal/engine/obsidianvault"
)

func TestHealthStates(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	vault := mkdir(t, base, "vault")
	mkdir(t, vault, "Legato/Notes")
	write(t, base, "file", "")
	write(t, vault, "Legato/page.md", "")
	mkdir(t, base, "outside")
	symlink(t, filepath.Join(base, "outside"), filepath.Join(vault, "away"))
	symlink(t, filepath.Join(vault, "Legato"), filepath.Join(vault, "inside"))
	rel, err := filepath.Rel(mustGetwd(t), vault)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, vault, folder, want string
	}{
		{"vault missing", filepath.Join(base, "nope"), "", obsidianvault.StateVaultMissing},
		{"vault is a file", filepath.Join(base, "file"), "", obsidianvault.StateVaultMissing},
		{"vault path relative", rel, "", obsidianvault.StateInvalidFolder},
		{"folder with ..", vault, "../outside", obsidianvault.StateInvalidFolder},
		{"folder absolute", vault, "/tmp", obsidianvault.StateInvalidFolder},
		{"folder dot-segment", vault, ".obsidian", obsidianvault.StateInvalidFolder},
		{"folder empty segment", vault, "Legato//Notes", obsidianvault.StateInvalidFolder},
		{"folder a link out of the vault", vault, "away", obsidianvault.StateInvalidFolder},
		{"root missing", vault, "Nope", obsidianvault.StateRootMissing},
		{"root a file", vault, "Legato/page.md", obsidianvault.StateRootMissing},
		{"root differs only by case", vault, "legato", obsidianvault.StateRootMissing},
		{"vault itself", vault, "", obsidianvault.StateOK},
		{"folder", vault, "Legato/Notes", obsidianvault.StateOK},
		{"folder a link inside the vault", vault, "inside", obsidianvault.StateOK},
	} {
		got := obsidianvault.New(tc.vault, tc.folder, obsidianvault.Options{}).Health()
		if got.State != tc.want {
			t.Errorf("%s: Health() = %+v, want state %s", tc.name, got, tc.want)
		}
		if got.State != obsidianvault.StateOK && got.Detail == "" {
			t.Errorf("%s: Health() has no detail", tc.name)
		}
	}
}

func TestHealthReportsARootItCannotWrite(t *testing.T) {
	t.Parallel()
	skipAsRoot(t)
	vault := t.TempDir()
	root := mkdir(t, vault, "ro")
	if err := os.Chmod(root, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
	got := obsidianvault.New(vault, "ro", obsidianvault.Options{}).Health()
	if got.State != obsidianvault.StateNotWritable {
		t.Fatalf("Health() = %+v, want not_writable", got)
	}
}

func TestHealthNeverCreatesAnything(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	vault := mkdir(t, base, "vault")
	before := tree(t, base)
	obsidianvault.New(filepath.Join(base, "missing"), "x", obsidianvault.Options{}).Health()
	obsidianvault.New(vault, "Legato/Notes", obsidianvault.Options{}).Health()
	obsidianvault.New(vault, "", obsidianvault.Options{}).Health()
	if after := tree(t, base); !slices.Equal(before, after) {
		t.Fatalf("Health changed the folder: %v -> %v", before, after)
	}
}

func mustGetwd(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return wd
}
