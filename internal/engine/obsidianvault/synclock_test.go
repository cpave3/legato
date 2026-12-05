package obsidianvault_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/obsidianvault"
)

// touch sets a path's modification time, not following a link.
func touch(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func TestSyncLockFreshByAge(t *testing.T) {
	t.Parallel()
	now := time.Now()
	for _, tc := range []struct {
		name string
		at   time.Time
		want bool
	}{
		{"touched a second ago", now.Add(-time.Second), true},
		{"touched six seconds ago", now.Add(-6 * time.Second), false},
		{"touched in the future", now.Add(time.Minute), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			vault := t.TempDir()
			touch(t, mkdir(t, vault, ".obsidian/.sync.lock"), tc.at)
			got, err := obsidianvault.SyncLockFresh(vault, now)
			if err != nil || got != tc.want {
				t.Fatalf("SyncLockFresh = %v, %v; want %v, nil", got, err, tc.want)
			}
		})
	}
}

func TestSyncLockFreshInAnyDotFolderOfAnyType(t *testing.T) {
	t.Parallel()
	now := time.Now()
	vault := t.TempDir()
	mkdir(t, vault, ".obsidian")
	// A vault may name another config folder; the lock may be a file.
	touch(t, write(t, vault, ".config-b/.sync.lock", ""), now)
	got, err := obsidianvault.SyncLockFresh(vault, now)
	if err != nil || !got {
		t.Fatalf("SyncLockFresh = %v, %v; want true, nil", got, err)
	}
}

func TestSyncLockFreshIgnoresWhatIsNotADotFolder(t *testing.T) {
	t.Parallel()
	now := time.Now()
	vault := t.TempDir()
	touch(t, mkdir(t, vault, "Notes/.sync.lock"), now)
	elsewhere := t.TempDir()
	touch(t, mkdir(t, elsewhere, ".sync.lock"), now)
	symlink(t, elsewhere, filepath.Join(vault, ".linked"))
	got, err := obsidianvault.SyncLockFresh(vault, now)
	if err != nil || got {
		t.Fatalf("SyncLockFresh = %v, %v; want false, nil", got, err)
	}
}

func TestSyncLockFreshMissingVault(t *testing.T) {
	t.Parallel()
	got, err := obsidianvault.SyncLockFresh(filepath.Join(t.TempDir(), "gone"), time.Now())
	if err != nil || got {
		t.Fatalf("SyncLockFresh = %v, %v; want false, nil", got, err)
	}
}

func TestSyncLockFreshUnreadableDotFolderIsAnError(t *testing.T) {
	t.Parallel()
	skipAsRoot(t)
	vault := t.TempDir()
	dot := mkdir(t, vault, ".obsidian")
	if err := os.Chmod(dot, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dot, 0o755) })
	if _, err := obsidianvault.SyncLockFresh(vault, time.Now()); err == nil {
		t.Fatal("SyncLockFresh read nothing and said nothing")
	}
}
