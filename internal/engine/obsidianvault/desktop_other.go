//go:build !linux && !darwin

package obsidianvault

// configDirs: no check here, so a caller cannot tell whether the desktop
// app syncs a vault.
func configDirs(Env) ([]configDir, error) { return nil, ErrUnsupported }
