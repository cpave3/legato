import { useToast } from "../../hooks/useToast"
import type { AgentInfo } from "../../lib/agentWire"
import type { AgentMenuEntry } from "../../lib/agentMenu"
import { AgentContextMenu } from "../AgentContextMenu"
import { agentContextEntries } from "./agentContextEntries"
import type { AgentActions } from "./useAgentActions"

// The right-click menu of an agent in the sidebar. The selected terminal's
// own menu is reused as it stands.
export function SidebarContextMenu({ agent, position, selected, terminalMenu, actions, dialogs, ntfyConfigured, resync, onDisconnect, onClose }: {
  agent: AgentInfo
  position: { x: number; y: number }
  selected: boolean
  terminalMenu: AgentMenuEntry[]
  actions: AgentActions
  dialogs: { rename: (agent: AgentInfo) => void; info: (agent: AgentInfo) => void; move: (agent: AgentInfo) => void }
  ntfyConfigured: boolean
  // The selected native agent's own refresh, which its panel fills in.
  resync: { readonly current: (() => void) | null }
  onDisconnect: () => void
  onClose: () => void
}) {
  const { addToast } = useToast()
  const entries = selected && !agent.has_chimera_endpoint ? terminalMenu : agentContextEntries(agent, {
    actions,
    ntfyConfigured,
    onRename: dialogs.rename,
    onMoveToGroup: dialogs.move,
    onShowInfo: dialogs.info,
    onError: (error) => addToast(error instanceof Error ? error.message : String(error), "error"),
    selected: selected ? { onResync: () => resync.current?.(), onDisconnect } : undefined,
  })
  return <AgentContextMenu agent={agent} position={position} onClose={onClose} entries={entries} />
}
