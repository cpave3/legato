import type { AgentInfo } from "../../lib/agentWire"
import type { AgentPlugins } from "../../hooks/useAgentPlugins"
import { PluginModal } from "../PluginModal"

// The plugin whose page is open for the selected agent, if any.
export function OpenPluginModal({ agentId, agent, plugins }: { agentId: string | null; agent: AgentInfo | undefined; plugins: AgentPlugins }) {
  if (!agentId || !plugins.shown) return null
  return <PluginModal key={`${agentId}:${plugins.shown.name}`} agentId={agentId} title={agent?.task_title || agentId} plugin={plugins.shown} onClose={plugins.close} />
}
