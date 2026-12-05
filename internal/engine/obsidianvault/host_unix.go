//go:build unix

package obsidianvault

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// flatpakTimeout bounds `flatpak ps`.
const flatpakTimeout = 5 * time.Second

// HostEnv is this host's Env: the home folder, $XDG_CONFIG_HOME, the
// hostname, kill(pid, 0) for PIDAlive and `flatpak ps` for FlatpakApps.
// A home or hostname it cannot read is left empty, which DesktopApps
// refuses or counts as possibly running.
func HostEnv() Env {
	// codeeval-ignore lost-errors/error-to-success: an empty Home makes DesktopApps return an error.
	home, _ := os.UserHomeDir()
	// codeeval-ignore lost-errors/error-to-success: an empty Hostname makes any SingletonLock count as running.
	host, _ := os.Hostname()
	return Env{
		Home:          home,
		XDGConfigHome: os.Getenv("XDG_CONFIG_HOME"),
		Hostname:      host,
		PIDAlive:      pidAlive,
		FlatpakApps:   flatpakApps,
	}
}

// pidAlive: kill(pid, 0) succeeds, or is refused (EPERM), only for a
// process that exists. 0 and below name process groups, never one process.
func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// flatpakApps runs `flatpak ps --columns=application`; without a flatpak
// binary it is an error, which counts only when a Flatpak config exists.
func flatpakApps() ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), flatpakTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "flatpak", "ps", "--columns=application").Output()
	if err != nil {
		return nil, err
	}
	return parseFlatpakPS(string(out)), nil
}
