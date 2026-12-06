package obsidianvault

import "syscall"

// changeTime is the change time of a stat (Ctim on this OS).
func changeTime(st *syscall.Stat_t) *syscall.Timespec { return &st.Ctim }
