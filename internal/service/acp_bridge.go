package service

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/cpave3/legato/internal/engine/acpbridge"
	"github.com/cpave3/legato/internal/engine/ipc"
)

// antigravityAgentKind is the adapter name of Antigravity agents.
const antigravityAgentKind = "antigravity"

// isACPAgentKind says whether Legato drives an agent tool over ACP, through
// `legato agent acp` and its bridge.
func isACPAgentKind(kind string) bool { return kind == antigravityAgentKind }

// discoverACPBridge binds an ACP agent to the bridge its pane runs. The
// bridge binds itself as it starts; this is the way back after the binding
// was lost while the session lived on, such as across a Legato restart.
func (a *agentService) discoverACPBridge(ctx context.Context, taskID string, agentSessionID int) error {
	lockfile, err := acpbridge.ReadLockfile(ipc.SocketDir(), taskID)
	if errors.Is(err, fs.ErrNotExist) {
		return ErrChimeraDiscoveryNotFound
	}
	if err != nil {
		return fmt.Errorf("reading the ACP bridge lockfile: %w", err)
	}
	if !isLoopbackHTTPURL(lockfile.URL) || !nativeEndpointServes(ctx, lockfile.URL, lockfile.SessionID, taskID) {
		return ErrChimeraDiscoveryNotFound
	}
	if err := a.bindBridge(ctx, agentSessionID, lockfile.SessionID, lockfile.URL); err != nil {
		return fmt.Errorf("persisting ACP bridge discovery: %w", err)
	}
	if a.bus != nil {
		a.bus.PublishAgentChimeraDiscovered(taskID)
	}
	return nil
}
