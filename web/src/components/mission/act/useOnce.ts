import { useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { useServer } from "../../../hooks/useServer"
import { queryKeys } from "../../../lib/query"

// useOnce does a thing once, reads every item again and closes.
export function useOnce(act: () => Promise<unknown>, off: boolean, onClose: () => void) {
  const { baseUrl } = useServer()
  const client = useQueryClient()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")
  async function run() {
    if (off || busy) return
    setBusy(true)
    setError("")
    try {
      await act()
      await client.invalidateQueries({ queryKey: queryKeys.workItems(baseUrl) })
      onClose()
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause))
      setBusy(false)
    }
  }
  return { busy, error, run: () => { void run() } }
}
