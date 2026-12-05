package obsidianvault

import "path/filepath"

// configDirs on macOS: the one app, native; XDGConfigHome and FlatpakApps
// are not used.
func configDirs(env Env) ([]configDir, error) {
	return []configDir{{InstallNative, filepath.Join(env.Home, "Library", "Application Support", "obsidian")}}, nil
}
