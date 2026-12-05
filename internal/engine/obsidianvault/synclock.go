package obsidianvault

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SyncLockStale is how long Obsidian Headless's lock lasts untouched: `ob
// sync` resets the lock's modification time every second while it runs,
// and counts a lock older than this as left behind.
const SyncLockStale = 5 * time.Second

// SyncLockFresh says whether another `ob sync` holds the vault now: some
// <vault>/<dot-folder>/.sync.lock (the config folder is ".obsidian" unless
// the vault names another) was touched less than SyncLockStale before now.
// The lock is an empty folder `ob` makes, but anything of that name counts.
// A modification time in the future counts too, so clock skew or a network
// share never lets two syncs run.
//
// A missing vault holds no lock. Links to dot-folders are not followed. A
// dot-folder that cannot be looked into is an error, which a caller should
// treat as a fresh lock.
func SyncLockFresh(vaultPath string, now time.Time) (bool, error) {
	entries, err := os.ReadDir(vaultPath)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var firstErr error
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), ".") {
			continue
		}
		info, err := os.Lstat(filepath.Join(vaultPath, e.Name(), ".sync.lock"))
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			if firstErr == nil {
				firstErr = fmt.Errorf("sync lock: %w", err)
			}
		case now.Sub(info.ModTime()) < SyncLockStale:
			return true, nil
		}
	}
	return false, firstErr
}
