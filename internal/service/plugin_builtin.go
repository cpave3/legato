package service

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Built-in plugins (LEG-1042) are folders of the repository's plugins/,
// embedded in the binary: a release is one file, which the self-updater
// replaces whole, so nothing can be installed beside it. An action needs a
// real folder to run from (its sandbox shows it read-only at
// /legato/plugin), so InstallBuiltinPlugins writes them out once per build,
// into a folder named for what they hold. They follow every rule a plugin
// of the plugins folder does, and start off.

// builtinPluginsFolder is the folder under the data folder that holds them.
const builtinPluginsFolder = "builtin-plugins"

// builtinPluginsAge is when an earlier build's copy is removed: well past
// what a Legato still running an older build would need.
const builtinPluginsAge = 7 * 24 * time.Hour

// InstallBuiltinPlugins writes the plugins of fsys, one folder each, under
// dataDir and returns their folder, which holds nothing else. It is written
// once for what fsys holds: a second call with the same plugins finds it.
func InstallBuiltinPlugins(fsys fs.FS, dataDir string) (string, error) {
	if fsys == nil || dataDir == "" {
		return "", errors.New("no built-in plugins to install, or no data folder to put them in")
	}
	files, sum, err := builtinFiles(fsys)
	if err != nil {
		return "", err
	}
	root := filepath.Join(dataDir, builtinPluginsFolder)
	dir := filepath.Join(root, sum)
	if info, err := os.Stat(dir); err == nil && info.IsDir() {
		return dir, nil
	}
	if err := placeBuiltinPlugins(root, dir, files); err != nil {
		return "", err
	}
	sweepBuiltinPlugins(root, sum)
	return dir, nil
}

// placeBuiltinPlugins writes files to a folder beside dir and renames it
// into place, so a crash leaves no half-written plugins there.
func placeBuiltinPlugins(root, dir string, files map[string][]byte) error {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(root, ".install-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	if err := writeBuiltinFiles(staging, files); err != nil {
		return err
	}
	err = os.Rename(staging, dir)
	if err == nil || errors.Is(err, fs.ErrExist) {
		return nil
	}
	// Another process may have installed the same plugins first.
	if info, statErr := os.Stat(dir); statErr == nil && info.IsDir() {
		return nil
	}
	return fmt.Errorf("installing the built-in plugins: %w", err)
}

// writeBuiltinFiles writes the plugins' files under dir.
func writeBuiltinFiles(dir string, files map[string][]byte) error {
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		// Embedded files keep no modes: a script is one that says so.
		mode := os.FileMode(0o644)
		if bytes.HasPrefix(content, []byte("#!")) {
			mode = 0o755
		}
		if err := os.WriteFile(path, content, mode); err != nil {
			return err
		}
	}
	return os.Chmod(dir, 0o755)
}

// builtinFiles are the files of fsys's plugin folders (its top-level
// folders), by slash path, and a name for what they hold.
func builtinFiles(fsys fs.FS) (map[string][]byte, string, error) {
	files := map[string][]byte{}
	hash := sha256.New()
	err := fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.Contains(path, "/") {
			return nil
		}
		content, err := fs.ReadFile(fsys, path)
		if err != nil {
			return err
		}
		files[path] = content
		fmt.Fprintf(hash, "%s\x00%d\x00", path, len(content))
		hash.Write(content)
		return nil
	})
	return files, hex.EncodeToString(hash.Sum(nil))[:16], err
}

// sweepBuiltinPlugins removes earlier builds' copies that have not been
// written for a while.
func sweepBuiltinPlugins(root, keep string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || entry.Name() == keep || time.Since(info.ModTime()) < builtinPluginsAge {
			continue
		}
		_ = os.RemoveAll(filepath.Join(root, entry.Name()))
	}
}
