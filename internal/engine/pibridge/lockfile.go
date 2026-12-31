package pibridge

import "github.com/cpave3/legato/internal/leaf/bridgelock"

// Lockfile advertises a running Pi RPC bridge so Legato can bind (or re-bind)
// a Pi agent session to it (internal/leaf/bridgelock).
type Lockfile = bridgelock.Lockfile

// ProtocolVersion names this bridge in its lockfile and in GET /v1/instance.
const ProtocolVersion = "legato-pi-bridge/1"

// Version aliases ProtocolVersion for lockfile callers.
const Version = ProtocolVersion

// dir is the Pi bridges' folder under Legato's runtime directory: their
// lockfiles and the Pi subprocess logs.
var dir = bridgelock.Dir{Name: "pi-bridge"}

// StatePath is the file of taskID's bridge with the given suffix (".json"
// for its lockfile, ".log" for Pi's stderr).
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
