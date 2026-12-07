// Package bridgelock is the lockfile a native bridge writes so Legato can
// find it again: one JSON file per task under a folder of the runtime
// directory, in the shape of a Chimera instance lockfile, so one discovery
// routine verifies every bridge. The Codex and ACP bridges use it, each
// with its own folder. It imports only the standard library (ADR 1).
package bridgelock

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
)

// Lockfile advertises a running bridge.
type Lockfile struct {
	PID       int    `json:"pid"`
	Port      int    `json:"port"`
	CWD       string `json:"cwd"`
	SessionID string `json:"sessionId"`
	StartedAt int64  `json:"startedAt"`
	Version   string `json:"version"`
	// URL is the bridge's endpoint including its secret path.
	URL string `json:"url"`
}

// Dir is one kind of bridge's folder under Legato's runtime directory, where
// it keeps what it shares with the rest of Legato. It is a folder of its
// own: Legato broadcasts IPC to every socket directly inside the runtime
// directory.
type Dir struct {
	// Name is the folder's name ("codex-bridge", "acp-bridge").
	Name string
}

// Path is the folder under runtimeDir.
func (d Dir) Path(runtimeDir string) string { return filepath.Join(runtimeDir, d.Name) }

// File is taskID's file with the given suffix (".json" for its lockfile).
func (d Dir) File(runtimeDir, taskID, suffix string) string {
	return filepath.Join(d.Path(runtimeDir), url.PathEscape(taskID)+suffix)
}

// Write publishes a bridge for taskID, replacing any earlier one.
func (d Dir) Write(runtimeDir, taskID string, lockfile Lockfile) error {
	if err := os.MkdirAll(d.Path(runtimeDir), 0o700); err != nil {
		return fmt.Errorf("creating bridge lockfile directory: %w", err)
	}
	data, err := json.Marshal(lockfile)
	if err != nil {
		return err
	}
	path := d.File(runtimeDir, taskID, ".json")
	temporary := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(temporary, data, 0o600); err != nil {
		return fmt.Errorf("writing bridge lockfile: %w", err)
	}
	if err := os.Rename(temporary, path); err != nil {
		os.Remove(temporary)
		return fmt.Errorf("publishing bridge lockfile: %w", err)
	}
	return nil
}

// Read returns the bridge advertised for taskID. The error wraps
// fs.ErrNotExist when none is.
func (d Dir) Read(runtimeDir, taskID string) (Lockfile, error) {
	var lockfile Lockfile
	data, err := os.ReadFile(d.File(runtimeDir, taskID, ".json"))
	if err != nil {
		return lockfile, err
	}
	if err := json.Unmarshal(data, &lockfile); err != nil {
		return lockfile, fmt.Errorf("parsing bridge lockfile: %w", err)
	}
	return lockfile, nil
}

// Remove withdraws taskID's lockfile if it still advertises endpointURL. A
// bridge that was replaced leaves its successor's in place.
func (d Dir) Remove(runtimeDir, taskID, endpointURL string) {
	lockfile, err := d.Read(runtimeDir, taskID)
	if err != nil || lockfile.URL != endpointURL {
		return
	}
	os.Remove(d.File(runtimeDir, taskID, ".json"))
}
