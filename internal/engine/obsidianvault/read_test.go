package obsidianvault_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/cpave3/legato/internal/engine/obsidianvault"
)

var versionPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func sha(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func TestReadReturnsTheBytesVersionAndKey(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "Legato")
	const content = "---\ntags: [a]\n---\n# Daily\n"
	write(t, root, "Notes/Daily.md", content)

	page, err := v.Read("notes/daily")
	if err != nil {
		t.Fatal(err)
	}
	if page.Path != "Notes/Daily.md" || string(page.Bytes) != content {
		t.Fatalf("Read = %q %q", page.Path, page.Bytes)
	}
	if page.Version != sha(content) || !versionPattern.MatchString(page.Version) {
		t.Fatalf("Version = %q, want %q", page.Version, sha(content))
	}
	if page.Key.Size != int64(len(content)) || page.Key.Inode == 0 || page.Key.ModTimeNs == 0 || page.Key.ChangeTimeNs == 0 {
		t.Fatalf("Key = %+v", page.Key)
	}
}

func TestReadRefusesAFileOverTheCap(t *testing.T) {
	t.Parallel()
	vault := t.TempDir()
	write(t, vault, "big.md", "12345")
	write(t, vault, "fits.md", "1234")
	v := obsidianvault.New(vault, "", obsidianvault.Options{MaxBytes: 4})
	if _, err := v.Read("fits.md"); err != nil {
		t.Fatalf("Read at the cap = %v", err)
	}
	_, err := v.Read("big.md")
	var tooLarge *obsidianvault.TooLargeError
	if !errors.As(err, &tooLarge) || tooLarge.Size != 5 || tooLarge.Limit != 4 {
		t.Fatalf("Read = %v, want TooLargeError{5, 4}", err)
	}
}

func TestReadOfALinkIsNotFound(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "")
	write(t, root, "real.md", "x")
	symlink(t, filepath.Join(root, "real.md"), filepath.Join(root, "alias.md"))
	if _, err := v.Read("alias.md"); !errors.Is(err, obsidianvault.ErrNotFound) {
		t.Fatalf("Read = %v, want ErrNotFound", err)
	}
}

func TestReadOfAFileThatChangesWhileReadIsUnstable(t *testing.T) {
	t.Parallel()
	v, root := newVault(t, "")
	path := write(t, root, "page.md", "before")
	obsidianvault.SetAfterRead(v, func() {
		if err := os.WriteFile(path, []byte("after, longer"), 0o644); err != nil {
			t.Error(err)
		}
	})
	if _, err := v.Read("page.md"); !errors.Is(err, obsidianvault.ErrUnstable) {
		t.Fatalf("Read = %v, want ErrUnstable", err)
	}
}

func TestReadOfAMissingRootIsRootUnavailable(t *testing.T) {
	t.Parallel()
	v := obsidianvault.New(filepath.Join(t.TempDir(), "gone"), "", obsidianvault.Options{})
	if _, err := v.Read("page.md"); !errors.Is(err, obsidianvault.ErrRootUnavailable) {
		t.Fatalf("Read = %v, want ErrRootUnavailable", err)
	}
}
