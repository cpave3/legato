//go:build !unix

package obsidianvault

import "os"

// HostEnv on an OS with no desktop-app check: DesktopApps returns
// ErrUnsupported whatever it holds.
func HostEnv() Env {
	// codeeval-ignore lost-errors/error-to-success: DesktopApps returns ErrUnsupported here whatever Home holds.
	home, _ := os.UserHomeDir()
	return Env{Home: home, PIDAlive: func(int) bool { return false }}
}
