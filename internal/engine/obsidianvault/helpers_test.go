package obsidianvault_test

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/cpave3/legato/internal/engine/obsidianvault"
)

// write puts a file at rel under dir, making its folders.
func write(t *testing.T, dir, rel, content string) string {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func mkdir(t *testing.T, dir, rel string) string {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func symlink(t *testing.T, target, at string) {
	t.Helper()
	if err := os.Symlink(target, at); err != nil {
		t.Fatal(err)
	}
}

// tree lists every name under dir, dot-files included, relative and sorted.
func tree(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	err := filepath.WalkDir(dir, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path != dir {
			rel, _ := filepath.Rel(dir, path)
			names = append(names, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(names)
	return names
}

func skipAsRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("permissions do not bind the root user")
	}
}

// newVault is a vault in a temporary folder with its root at folder.
func newVault(t *testing.T, folder string) (*obsidianvault.Vault, string) {
	t.Helper()
	vault := t.TempDir()
	root := mkdir(t, vault, folder)
	return obsidianvault.New(vault, folder, obsidianvault.Options{MaxBytes: 1 << 20}), root
}
