import type { AgentInfo } from "../../lib/agentWire"
import type { AgentPlugins } from "../../hooks/useAgentPlugins"
import { PluginModal } from "../PluginModal"

// The plugin whose page is open for the selected agent, if any.
export function OpenPluginModal({ agentId, agent, plugins }: { agentId: string | null; agent: AgentInfo | undefined; plugins: AgentPlugins }) {
  if (!agentId || !plugins.shown) return null
  const { plugin, entry } = plugins.shown
  return <PluginModal key={`${agentId}:${plugin.name}:${entry.page}:${entry.view ?? ""}`} agentId={agentId} title={agent?.task_title || agentId} plugin={plugin} entry={entry} onClose={plugins.close} />
}
