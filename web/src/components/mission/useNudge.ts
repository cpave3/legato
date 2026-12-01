import { useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { useServer } from "../../hooks/useServer"
import { queryKeys } from "../../lib/query"
import { nudgeWorkItem } from "../../lib/workItems"

// useNudge nudges an item, and says whether it does now and what failed.
export function useNudge(taskId: string) {
  const { baseUrl } = useServer()
  const client = useQueryClient()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")
  async function run() {
    setBusy(true)
    setError("")
    try {
      await nudgeWorkItem(baseUrl, taskId)
      await client.invalidateQueries({ queryKey: queryKeys.workItems(baseUrl) })
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause))
    } finally {
      setBusy(false)
    }
  }
  return { busy, error, run: () => { void run() } }
}
