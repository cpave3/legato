package codexbridge

import "github.com/cpave3/legato/internal/leaf/bridgelock"

// Lockfile advertises a running bridge so Legato can bind (or re-bind) a
// Codex agent to it (internal/leaf/bridgelock).
type Lockfile = bridgelock.Lockfile

// Version names this bridge in its lockfile and in GET /v1/instance.
const Version = protocolVersion

// dir is the Codex bridges' folder under Legato's runtime directory: their
// lockfiles, the app servers' tokens and the bridges' logs.
var dir = bridgelock.Dir{Name: "codex-bridge"}

// StatePath is the file of taskID's bridge with the given suffix (".json"
// for its lockfile).
func StatePath(runtimeDir, taskID, suffix string) string { return dir.File(runtimeDir, taskID, suffix) }

// WriteLockfile publishes a bridge for taskID, replacing any earlier one.
func WriteLockfile(runtimeDir, taskID string, lockfile Lockfile) error {
	return dir.Write(runtimeDir, taskID, lockfile)
}

// ReadLockfile returns the bridge advertised for taskID. The error wraps
// fs.ErrNotExist when none is.
func ReadLockfile(runtimeDir, taskID string) (Lockfile, error) { return dir.Read(runtimeDir, taskID) }

// RemoveLockfile withdraws taskID's lockfile if it still advertises
// endpointURL.
func RemoveLockfile(runtimeDir, taskID, endpointURL string) {
	dir.Remove(runtimeDir, taskID, endpointURL)
}
