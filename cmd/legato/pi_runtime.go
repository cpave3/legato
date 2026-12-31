package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/cpave3/legato/config"
)

// piCommand is the pi executable Legato starts: the configured
// adapters.pi.command, else pi on PATH, else ~/.local/bin/pi.
// It returns "pi" when none is found so the launch fails saying so.
func piCommand(cfg *config.Config) string {
	if cfg != nil {
		if configured := strings.TrimSpace(cfg.Adapters["pi"].Command); configured != "" {
			if found, err := exec.LookPath(configured); err == nil {
				if absolute, err := filepath.Abs(found); err == nil {
					return absolute
				}
			}
			return configured
		}
	}
	if found, err := exec.LookPath("pi"); err == nil {
		if absolute, err := filepath.Abs(found); err == nil {
			return absolute
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		local := filepath.Join(home, ".local", "bin", "pi")
		if info, err := os.Stat(local); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return local
		}
	}
	return "pi"
}
