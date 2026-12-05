package obsidianvault

import "path/filepath"

// configDirs on Linux: native (an AppImage included) under
// $XDG_CONFIG_HOME when it is absolute, and always ~/.config, since the
// app may have started with another environment; then Flatpak and Snap.
//
// The Flatpak folder is confirmed on a real install (LEG-847). The Snap
// folder is UNCONFIRMED: it comes from Obsidian's shipped code (1.15.1),
// not from an install.
func configDirs(env Env) ([]configDir, error) {
	var dirs []configDir
	if filepath.IsAbs(env.XDGConfigHome) {
		dirs = append(dirs, configDir{InstallNative, filepath.Join(env.XDGConfigHome, "obsidian")})
	}
	return append(dirs,
		configDir{InstallNative, filepath.Join(env.Home, ".config", "obsidian")},
		configDir{InstallFlatpak, filepath.Join(env.Home, ".var", "app", FlatpakAppID, "config", "obsidian")},
		configDir{InstallSnap, filepath.Join(env.Home, "snap", "obsidian", "current", ".config", "obsidian")},
	), nil
}
