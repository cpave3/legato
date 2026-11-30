import { useCallback, useEffect, useState } from "react"
import { useSwarmEvents } from "../../hooks/useSwarmEvents"
import type { AgentInfo } from "../../lib/agentWire"

// The swarm the selected agent belongs to, or single: the selected agent
// alone. An agent that stopped running, or left the list, makes way for its
// swarm's conductor (conductorFallback).
export function useSwarmInView({ selectedId, selectedAgent, runningAgents, conductorFallback }: {
  selectedId: string | null
  selectedAgent: AgentInfo | undefined
  runningAgents: AgentInfo[]
  conductorFallback: (taskId: string) => void
}) {
  const { states, fetchState } = useSwarmEvents()
  const [single, setSingle] = useState(false)
  const [activeParentId, setActiveParentId] = useState<string | null>(null)
  const ownParentId = selectedAgent?.parent_task_id
  const parentId = ownParentId ?? activeParentId
  const shown = Boolean(parentId && !single)
  const conductor = parentId
    ? runningAgents.find((agent) => agent.parent_task_id === parentId && agent.role === "conductor")
    : undefined

  useEffect(() => {
    setActiveParentId(ownParentId && !single ? ownParentId : null)
  }, [ownParentId, selectedId, single])

  useEffect(() => {
    if (selectedId && selectedAgent?.status !== "running" && conductor) conductorFallback(conductor.task_id)
  }, [conductor, selectedAgent, selectedId, conductorFallback])

  useEffect(() => {
    if (parentId && shown) void fetchState(parentId)
  }, [fetchState, parentId, shown])

  const refresh = useCallback((parent: string) => { fetchState(parent) }, [fetchState])
  const status = parentId ? states[parentId]?.status ?? null : null

  return { parentId, shown, conductor, setSingle, status, refresh }
}
