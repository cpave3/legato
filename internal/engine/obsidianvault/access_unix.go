//go:build linux || darwin

package obsidianvault

import "golang.org/x/sys/unix"

// writable says whether this process may write in a folder, asked of the
// kernel rather than tried with a probe file, which a synced vault would
// carry to other devices.
func writable(path string) error {
	return unix.Access(path, unix.W_OK)
}

// readable says whether this process may list a folder and open what is in it.
func readable(path string) error {
	return unix.Access(path, unix.R_OK|unix.X_OK)
}
