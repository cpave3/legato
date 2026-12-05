//go:build linux || darwin

package obsidianvault

import (
	"io/fs"
	"syscall"
)

// sysKey is the change time and inode of a stat.
func sysKey(info fs.FileInfo) (changeTimeNs int64, inode uint64) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0
	}
	return changeTime(st).Nano(), st.Ino
}
