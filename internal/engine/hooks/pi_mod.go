package hooks

import (
	"bytes"
	"embed"
	"fmt"
	"os"
	"path/filepath"
)

//go:embed all:pimod/legato
var piModFS embed.FS

// InstallPiMod writes the embedded Pi extension under root/legato.
// Unchanged files keep their mtimes so live sessions are not disturbed.
func InstallPiMod(root string) (string, error) {
	dir := filepath.Join(root, "legato")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("installing the Pi extension: %w", err)
	}
	content, err := piModFS.ReadFile("pimod/legato/index.ts")
	if err != nil {
		return "", fmt.Errorf("reading the Pi extension: %w", err)
	}
	path := filepath.Join(dir, "index.ts")
	if existing, err := os.ReadFile(path); err == nil && bytes.Equal(existing, content) {
		return dir, nil
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		return "", fmt.Errorf("installing the Pi extension: %w", err)
	}
	return dir, nil
}
