import { useQuery } from "@tanstack/react-query"
import { useEffect, useRef } from "react"
import { fetchAgentChanges, type AgentChanges, type ChangesFrom } from "../lib/agentChanges"
import { queryKeys } from "../lib/query"
import { useServer } from "./useServer"

// What one agent's work has changed. It is read when the agent comes into
// view, when it stops working, and when refresh is called: never on a timer.
export function useAgentChanges(taskId: string | null | undefined, from: ChangesFrom, activity?: string) {
  const { baseUrl } = useServer()
  const query = useQuery<AgentChanges, Error>({
    queryKey: queryKeys.agentChanges(baseUrl, taskId ?? "", from),
    queryFn: () => fetchAgentChanges(baseUrl, taskId ?? "", from),
    enabled: Boolean(taskId),
    refetchOnMount: "always",
  })
  const { refetch } = query

  const before = useRef({ taskId, activity })
  useEffect(() => {
    const stopped = before.current.taskId === taskId && before.current.activity === "working" && activity !== "working"
    before.current = { taskId, activity }
    if (stopped && taskId) void refetch()
  }, [taskId, activity, refetch])

  return {
    changes: query.data ?? null,
    loading: query.isFetching,
    error: query.error?.message ?? null,
    refresh: () => { void refetch() },
  }
}
