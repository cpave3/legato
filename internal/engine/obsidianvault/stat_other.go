//go:build !linux && !darwin

package obsidianvault

import "io/fs"

// sysKey: this OS gives no change time or inode, so a ChangeKey holds the
// size and modification time alone. The package is meant for Linux and
// macOS; this file only lets it build elsewhere.
func sysKey(fs.FileInfo) (changeTimeNs int64, inode uint64) { return 0, 0 }
