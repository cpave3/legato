package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/cpave3/legato/config"
)

// antigravityCommand is the agy executable Legato starts: the configured
// adapters.antigravity.command, else agy on PATH, else ~/.local/bin/agy
// (where agy's installer puts it, and which a service's PATH may lack).
// It is "agy" when none is found, so the launch fails saying so.
func antigravityCommand(cfg *config.Config) string {
	if cfg != nil {
		if configured := strings.TrimSpace(cfg.Adapters["antigravity"].Command); configured != "" {
			if found, err := exec.LookPath(configured); err == nil {
				if absolute, err := filepath.Abs(found); err == nil {
					return absolute
				}
			}
			return configured
		}
	}
	if found, err := exec.LookPath("agy"); err == nil {
		if absolute, err := filepath.Abs(found); err == nil {
			return absolute
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		local := filepath.Join(home, ".local", "bin", "agy")
		if info, err := os.Stat(local); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return local
		}
	}
	return "agy"
}

// antigravityInstalled says whether agy can be found.
func antigravityInstalled(cfg *config.Config) bool {
	return filepath.IsAbs(antigravityCommand(cfg))
}
