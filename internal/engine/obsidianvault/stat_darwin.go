package obsidianvault

import "syscall"

// changeTime is the change time of a stat (Ctimespec on this OS).
func changeTime(st *syscall.Stat_t) *syscall.Timespec { return &st.Ctimespec }
