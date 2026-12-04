// What the Agents page reads from its settings and agents: pure, so the
// page and its parts read them the same way.
import type { Settings } from "../../hooks/useSettings"
import type { AgentInfo, WSMessage } from "../../lib/agentWire"

// The settings that change what the page offers; all off until they are read.
export function pageSettings(settings: Settings | undefined) {
  return {
    ntfyConfigured: Boolean(settings?.ntfy_configured),
    swarmEnabled: Boolean(settings?.swarm_enabled),
    voiceEnabled: Boolean(settings?.voice_enabled),
    dockerInSandbox: Boolean(settings?.sandbox_enabled && settings?.sandbox_docker_enabled),
  }
}

// The agents whose terminals are streamed: the selected one and, while its
// swarm is shown, its conductor. A native agent has no terminal to stream,
// and the ensemble shows none.
export function streamedAgentIds({ agents, selectedId, conductorId, swarmShown, ensemble }: {
  agents: AgentInfo[]
  selectedId: string | null
  conductorId: string | undefined
  swarmShown: boolean
  ensemble: boolean
}): string[] {
  if (!selectedId || ensemble) return []
  const ids = swarmShown ? [conductorId, selectedId] : [selectedId]
  return Array.from(new Set(ids.filter((id): id is string => Boolean(id))))
    .filter((id) => !agents.find((agent) => agent.task_id === id)?.has_chimera_endpoint)
}

// A message from the ensemble, as the agent's own message box sends it: a
// native agent at work reads a queued message at its next step.
export function ensembleMessage(agents: AgentInfo[], taskId: string, content: string): WSMessage {
  const agent = agents.find((candidate) => candidate.task_id === taskId)
  const queue = Boolean(agent?.has_chimera_endpoint) && agent?.activity === "working"
  return { type: "agent_message", agent_id: taskId, content, ...(queue ? { queue: true } : {}) }
}
