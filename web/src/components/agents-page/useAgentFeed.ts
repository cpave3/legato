import { useCallback, useEffect, useState } from "react"
import { useServer } from "../../hooks/useServer"
import { useWebSocket } from "../../hooks/useWebSocket"
import { apiFetch } from "../../lib/api"
import type { AgentInfo, WSMessage } from "../../lib/agentWire"

const CHANGES_AGENTS = new Set<WSMessage["type"]>(["agents_changed", "agent_stage_changed", "work_items_changed"])

// Every agent, read when the page opens, when another agent is selected and
// whenever the server says they changed. onMessage hears every message.
export function useAgentFeed(selectedId: string | null, onMessage: (message: WSMessage) => void) {
  const { subscribe } = useWebSocket()
  const { baseUrl } = useServer()
  const [agents, setAgents] = useState<AgentInfo[]>([])

  const fetchAgents = useCallback(async () => {
    try {
      const res = await apiFetch(baseUrl, "/api/agents")
      if (res.status === 401) {
        window.location.reload()
        return
      }
      const data: AgentInfo[] = await res.json()
      setAgents(data)
    } catch {
      // ignore fetch errors
    }
  }, [baseUrl])

  useEffect(() => {
    fetchAgents()
    return subscribe((msg: WSMessage) => {
      if (msg.type === "agent_list" && msg.agents) setAgents(msg.agents)
      // A swarm that changed may have new workers.
      if (CHANGES_AGENTS.has(msg.type) || (msg.type === "swarm_changed" && msg.parent_task_id)) fetchAgents()
      onMessage(msg)
    })
  }, [fetchAgents, subscribe, selectedId, onMessage])

  return { agents, fetchAgents }
}
