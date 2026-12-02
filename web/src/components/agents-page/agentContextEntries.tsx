import { Bell, BellOff, FolderInput, Info, Network, Pencil, RefreshCw, RotateCw, Shield, Skull, Sparkles, Terminal, Unplug, UserRound } from "lucide-react"
import { canBeNative } from "../../lib/agentKind"
import { canReloadAgent } from "../../lib/agentReload"
import type { AgentInfo } from "../../lib/agentWire"
import type { AgentMenuEntry } from "../../lib/agentMenu"
import type { AgentActions } from "./useAgentActions"

const icon = (Icon: typeof Pencil) => <Icon size={14} />

interface ContextMenuOptions {
  actions: AgentActions
  ntfyConfigured: boolean
  onRename: (agent: AgentInfo) => void
  onMoveToGroup: (agent: AgentInfo) => void
  onShowInfo: (agent: AgentInfo) => void
  onError: (error: unknown) => void
  // What only the selected agent's menu has: its panel's refresh, and leaving
  // it. Absent for another agent.
  selected?: { onResync: () => void; onDisconnect: () => void }
}

// The entry that moves an agent to its native panel, or back to its terminal.
function panelEntry(agent: AgentInfo, { actions, onError }: ContextMenuOptions): AgentMenuEntry | undefined {
  if (agent.has_chimera_endpoint) {
    return { label: "Downgrade to tmux", icon: icon(Terminal), onSelect: () => actions.downgrade(agent.task_id).catch(onError) }
  }
  if (!canBeNative(agent.agent_kind)) return undefined
  return {
    label: agent.agent_kind === "chimera" ? "Upgrade to native Chimera" : "Upgrade to native panel",
    icon: icon(Sparkles),
    onSelect: () => actions.upgrade(agent.task_id).catch(onError),
  }
}

// What the right-click menu of an agent in the sidebar offers: the entries of
// the More actions menu of that agent that name the agent by itself. Those
// that act on the open terminal (refreshing it, prompt detection) have
// nothing to act on here: the page shows the selected terminal's own menu.
export function agentContextEntries(agent: AgentInfo, options: ContextMenuOptions): AgentMenuEntry[] {
  const { actions, selected } = options
  const entries: AgentMenuEntry[] = [{ label: "Rename", icon: icon(Pencil), onSelect: () => options.onRename(agent) }]
  if (!agent.reeve) entries.push({ label: "Move to group…", icon: icon(FolderInput), onSelect: () => options.onMoveToGroup(agent) })
  entries.push({ label: "Agent info", icon: icon(Info), onSelect: () => options.onShowInfo(agent) })
  if (selected && agent.has_chimera_endpoint) {
    entries.push({ label: "Refresh from snapshot", icon: icon(RefreshCw), onSelect: selected.onResync })
  }
  if (options.ntfyConfigured) {
    entries.push({
      label: agent.notify_enabled ? "Disable notify" : "Enable notify",
      icon: icon(agent.notify_enabled ? Bell : BellOff),
      onSelect: () => actions.toggleNotify(agent),
    })
  }
  const panel = panelEntry(agent, options)
  if (panel) entries.push(panel)
  if (canReloadAgent(agent)) entries.push({ label: "Reload agent", icon: icon(RotateCw), onSelect: () => actions.reload(agent) })
  const sandboxSwitch = actions.sandboxSwitchOf(agent)
  if (sandboxSwitch) entries.push({ ...sandboxSwitch, icon: icon(Shield) })
  const hostNetworkSwitch = actions.hostNetworkSwitchOf(agent)
  if (hostNetworkSwitch) entries.push({ ...hostNetworkSwitch, icon: icon(Network) })
  const accountMove = actions.accountMoveOf(agent)
  if (accountMove) entries.push({ ...accountMove, icon: icon(UserRound) })
  if (selected) entries.push({ label: "Disconnect", icon: icon(Unplug), onSelect: selected.onDisconnect })
  entries.push({ label: "Kill agent", icon: icon(Skull), onSelect: () => actions.kill(agent.task_id, agent.role), danger: true })
  return entries
}
