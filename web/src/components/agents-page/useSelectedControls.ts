import { useCallback } from "react"
import type { AgentInfo } from "../../lib/agentWire"
import { canBeNative } from "../../lib/agentKind"
import { canReloadAgent } from "../../lib/agentReload"
import type { AgentActions } from "./useAgentActions"

// What the selected agent's own controls do: its header's menu, its native
// panel and its message box offer the same ones. Those an agent has no use
// for are absent.
export function useSelectedControls({ selectedId, agent, actions, dialogs, ntfyConfigured, onDisconnect }: {
  selectedId: string | null
  // Absent until the agents are read, and once it is gone.
  agent: AgentInfo | undefined
  actions: AgentActions
  dialogs: { rename: (agent: AgentInfo) => void; info: (agent: AgentInfo) => void; move: (agent: AgentInfo) => void }
  ntfyConfigured: boolean
  onDisconnect: () => void
}) {
  const { upgrade, downgrade } = actions
  const onUpgrade = useCallback(async () => {
    if (selectedId) await upgrade(selectedId)
  }, [selectedId, upgrade])
  const onDowngrade = useCallback(async () => {
    if (selectedId) await downgrade(selectedId)
  }, [selectedId, downgrade])

  return {
    onKill: () => { if (selectedId) void actions.kill(selectedId, agent?.role) },
    onRename: () => { if (agent) dialogs.rename(agent) },
    onShowInfo: agent && (() => dialogs.info(agent)),
    onMoveToGroup: agent && !agent.reeve ? () => dialogs.move(agent) : undefined,
    onReload: agent && canReloadAgent(agent) ? () => { void actions.reload(agent) } : undefined,
    switchSandbox: actions.sandboxSwitchOf(agent),
    switchHostNetwork: actions.hostNetworkSwitchOf(agent),
    switchAccount: actions.accountMoveOf(agent),
    onUpgrade: canBeNative(agent?.agent_kind) ? onUpgrade : undefined,
    onDowngrade,
    onDisconnect,
    ntfyConfigured,
    notifyEnabled: agent?.notify_enabled,
    onToggleNotify: () => { if (agent) void actions.toggleNotify(agent) },
  }
}

export type SelectedControls = ReturnType<typeof useSelectedControls>
