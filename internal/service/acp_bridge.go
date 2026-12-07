package service

import (
	"context"

	"github.com/cpave3/legato/internal/engine/acpbridge"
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
	return a.discoverBridge(ctx, taskID, agentSessionID, "ACP", acpbridge.ReadLockfile)
}
