package sandbox

import "golang.org/x/sys/unix"

// cloneTree copies a folder as an APFS clone: its files share their blocks
// until one side writes, so a checkout's copy costs nothing up front.
func cloneTree(src, dst string) error {
	return unix.Clonefile(src, dst, unix.CLONE_NOFOLLOW)
}
