package config

import "path/filepath"

// PluginsConfig is where Legato finds its plugins. See docs/ai/plugins.md.
type PluginsConfig struct {
	// Dir is the plugins folder: one folder per plugin, each with a
	// PLUGIN.yaml. <legato home>/plugins (~/.legato/plugins) when empty.
	Dir string `yaml:"dir"`
}

// ResolvePluginsDir is the plugins folder: plugins.dir, else plugins in
// Legato's home folder (~/.legato, or $LEGATO_HOME), which the caller passes
// since config reads no other package.
func ResolvePluginsDir(cfg *Config, legatoHome string) string {
	if cfg.Plugins.Dir != "" {
		return cfg.Plugins.Dir
	}
	return filepath.Join(legatoHome, "plugins")
}
