import { useCallback, useEffect, useRef, useState } from "react"
import { useServer } from "./useServer"
import { useWebSocket } from "./useWebSocket"
import { type WSMessage } from "../lib/agentWire"
import { fetchTaskActivity, toRelatedWork, emptyActivity, type RelatedWorkItem } from "../lib/task-activity"
import { coalesce, isRunChange } from "../lib/querySync"

interface AsyncState {
  items: RelatedWorkItem[]
  loading: boolean
  error: string | null
  refresh: () => Promise<void>
}

// The changes that name the task they are of.
const TASK_CHANGES = new Set<WSMessage["type"]>(["plan_changed", "review_changed", "design_changed"])

/**
 * Fetches related plans/designs/reviews/workflows for a task and keeps them fresh via
 * plan_changed / design_changed / review_changed / workflow_changed WebSocket events targeting
 * the same task. Workflow events don't carry a task_id, so a workflow_changed
 * for any run triggers a refetch (the activity endpoint filters by task).
 */
export function useTaskActivity(taskId: string): AsyncState {
  const { baseUrl } = useServer()
  const { subscribe } = useWebSocket()
  const [items, setItems] = useState<RelatedWorkItem[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const requestIdRef = useRef(0)

  const refresh = useCallback(async () => {
    const requestId = ++requestIdRef.current
    // No task has no related work: drop the last task's, and any answer
    // still on its way for it.
    if (!taskId) {
      setItems([])
      setLoading(false)
      return
    }
    try {
      setError(null)
      const activity = await fetchTaskActivity(baseUrl, taskId)
      if (requestId === requestIdRef.current) setItems(toRelatedWork(activity))
    } catch (cause) {
      if (requestId === requestIdRef.current) {
        setError(cause instanceof Error ? cause.message : String(cause))
        setItems(toRelatedWork(emptyActivity()))
      }
    } finally {
      if (requestId === requestIdRef.current) setLoading(false)
    }
  }, [baseUrl, taskId])

  useEffect(() => { void refresh() }, [refresh])

  useEffect(() => {
    // A run's changes come several at once: one refetch for them.
    const refreshRuns = coalesce(() => void refresh())
    const unsubscribe = subscribe((message: WSMessage) => {
      if (TASK_CHANGES.has(message.type) && message.task_id === taskId) return void refresh()
      // workflow_changed carries no task_id; refetch so workflow-spawned agents
      // reflect step transitions. The activity endpoint filters to this task.
      // Whether a run needs the operator is the state engine's, which can
      // change with no step moving: work_items_changed says it did.
      if (isRunChange(message) || message.type === "work_items_changed") refreshRuns()
    })
    return () => {
      refreshRuns.cancel()
      unsubscribe()
    }
  }, [refresh, subscribe, taskId])

  return { items, loading, error, refresh }
}
