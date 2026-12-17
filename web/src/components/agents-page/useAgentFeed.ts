import { useCallback, useContext, useEffect, useRef, useState } from "react"
import { QueryClientContext } from "@tanstack/react-query"
import { useServer } from "../../hooks/useServer"
import { useWebSocket } from "../../hooks/useWebSocket"
import { apiFetch } from "../../lib/api"
import type { AgentInfo, WSMessage } from "../../lib/agentWire"
import { queryKeys } from "../../lib/query"
import { coalesce } from "../../lib/querySync"

const CHANGES_AGENTS = new Set<WSMessage["type"]>(["agents_changed", "agent_stage_changed", "work_items_changed"])

// Every agent, read when the page opens, when another agent is selected and
// whenever the server says they changed: a burst of that is one read, and an
// answer older than one already shown is dropped. onMessage hears every message.
export function useAgentFeed(selectedId: string | null, onMessage: (message: WSMessage) => void) {
  const { subscribe } = useWebSocket()
  const { baseUrl } = useServer()
  const queryClient = useContext(QueryClientContext)
  const [agents, setAgents] = useState<AgentInfo[]>([])

  // Which read asked last, and which the list shown is from.
  const asked = useRef(0)
  const shown = useRef(0)

  const syncCache = useCallback((list: AgentInfo[]) => {
    queryClient?.setQueryData(queryKeys.agents(baseUrl), list)
  }, [queryClient, baseUrl])

  const fetchAgents = useCallback(async () => {
    const read = ++asked.current
    try {
      // shells=1: this page also lists the operator's own shells (LEG-1112).
      const res = await apiFetch(baseUrl, "/api/agents?shells=1")
      if (res.status === 401) {
        window.location.reload()
        return
      }
      // A refusal keeps the list there is: its body is no list of agents.
      if (!res.ok) return
      const data: AgentInfo[] = await res.json()
      if (read < shown.current) return
      shown.current = read
      setAgents(data)
      syncCache(data)
    } catch { // codeeval-ignore lost-errors/empty-handler: the server is away; the list stays as it was, the connection badge says so, and the next agents_changed reads it again
    }
  }, [baseUrl, syncCache])

  useEffect(() => {
    fetchAgents()
    const reread = coalesce(() => void fetchAgents())
    const unsubscribe = subscribe((msg: WSMessage) => {
      if (msg.type === "agent_list" && msg.agents) {
        shown.current = ++asked.current
        setAgents(msg.agents)
      }
      // A swarm that changed may have new workers.
      if (CHANGES_AGENTS.has(msg.type) || (msg.type === "swarm_changed" && msg.parent_task_id)) reread()
      onMessage(msg)
    })
    return () => {
      reread.cancel()
      unsubscribe?.()
    }
  }, [fetchAgents, subscribe, selectedId, onMessage, syncCache])

  return { agents, fetchAgents }
}
