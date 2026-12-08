import { useCallback, useEffect, useMemo, useState } from "react"
import { useServer } from "./useServer"
import { useWebSocket } from "./useWebSocket"
import { type AgentInfo, type WSMessage } from "../lib/agentWire"
import { apiFetch } from "../lib/api"
import { subjectAgent, type AgentSubject, type SubjectAgent } from "../lib/subjectAgent"

interface RunningAgentState {
  agent: AgentInfo | null
  agents: AgentInfo[]
  loading: boolean
}

// useSubjectAgent is the agent a page's subject leads to (subjectAgent),
// kept current from the agents list the server pushes. It reads nothing for
// a subject that names no agent and no task.
export function useSubjectAgent(subject: AgentSubject): SubjectAgent & { loading: boolean } {
  const { baseUrl } = useServer()
  const ws = useWebSocket()
  const subscribe = ws?.subscribe
  const { agentId, taskId, fallbackTaskId } = subject
  const named = Boolean(agentId || taskId || fallbackTaskId)
  const [agents, setAgents] = useState<AgentInfo[]>([])
  const [loading, setLoading] = useState(named)

  const refresh = useCallback(async () => {
    if (!named) {
      setAgents([])
      setLoading(false)
      return
    }
    try {
      const res = await apiFetch(baseUrl, "/api/agents")
      if (!res.ok) return
      // Anything but a list (a server too old, a proxy's page) offers no agent.
      const body: unknown = await res.json()
      setAgents(Array.isArray(body) ? body as AgentInfo[] : [])
    } catch {
      // codeeval-ignore lost-errors/error-to-success: the button is a shortcut; without the list it is not offered, and the next agents_changed reads it again
      setAgents([])
    } finally {
      setLoading(false)
    }
  }, [baseUrl, named])

  useEffect(() => { void refresh() }, [refresh])

  useEffect(() => {
    if (!subscribe || !named) return
    return subscribe((message: WSMessage) => {
      if (message.type === "agents_changed") void refresh()
      if (message.type === "agent_list" && message.agents) setAgents(message.agents)
    })
  }, [named, refresh, subscribe])

  const resolved = useMemo(() => subjectAgent(agents, { agentId, taskId, fallbackTaskId }), [agents, agentId, taskId, fallbackTaskId])
  return { ...resolved, loading }
}

/** Returns running agents tied to a task and its main-slot-first destination. */
export function useRunningAgent(taskId: string): RunningAgentState {
  const { live, related, loading } = useSubjectAgent({ taskId })
  return { agent: live, agents: related, loading }
}
