import { useQueryClient } from "@tanstack/react-query"
import { useState } from "react"
import { useNavigate } from "react-router-dom"
import { useServer } from "../../hooks/useServer"
import { reasonText } from "../../lib/nativeAgentView"
import { queryKeys } from "../../lib/query"
import { forgetSession, restoreSession, type SessionEntry } from "../../lib/sessionHistory"

// useSessionActions restores or forgets a session, one action at a time,
// keeping the reason the last one failed (a refusal's reason included).
export function useSessionActions(entry: SessionEntry, onClose: () => void) {
  const { baseUrl } = useServer()
  const queryClient = useQueryClient()
  const navigate = useNavigate()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")

  // opened refreshes the history and goes to the agent the session now runs in.
  const opened = async (taskId: string) => {
    await queryClient.invalidateQueries({ queryKey: [baseUrl, "sessions"] })
    await queryClient.invalidateQueries({ queryKey: queryKeys.session(baseUrl, entry.id) })
    navigate(`/agents?task=${encodeURIComponent(taskId)}`)
  }

  const act = async (action: () => Promise<void>) => {
    setError("")
    setBusy(true)
    try {
      await action()
    } catch (reason) {
      setError(reasonText(reason))
    } finally {
      setBusy(false)
    }
  }

  const restore = (target: "task" | "new_task", fresh?: { workingDir?: string }) =>
    act(async () => opened((await restoreSession(baseUrl, entry.id, target, fresh)) || entry.task_id))

  const forget = () => act(async () => {
    await forgetSession(baseUrl, entry.id)
    await queryClient.invalidateQueries({ queryKey: [baseUrl, "sessions"] })
    onClose()
  })

  return { busy, error, restore, forget, opened }
}
