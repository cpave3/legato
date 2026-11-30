import { useState } from "react"
import { useServer } from "../../hooks/useServer"
import { useToast, type ToastItem } from "../../hooks/useToast"
import { ProviderSyncConflictError, syncBoard, type ProviderSyncResult } from "../../lib/board"
import { providerLabel, sortProviders } from "../../lib/providers"
import { errorMessage } from "./boardOverlay"

function providerSyncMessage(result: ProviderSyncResult): { message: string; type: ToastItem["variant"] } {
  const sources = sortProviders(Object.keys(result)).map((name) => [providerLabel(name), result[name]] as const)
  const failed = sources.filter(([, source]) => source.status === "failed")
  const completed = sources.filter(([, source]) => source.status === "completed")
  if (failed.length > 0) {
    const details = failed.map(([name, source]) => `${name}: ${source.error || "failed"}`).join("; ")
    const prefix = completed.length > 0 ? "Provider sync partially completed" : "Provider sync failed"
    return { message: `${prefix} — ${details}`, type: "error" }
  }
  if (completed.length === 0) return { message: "No providers are configured", type: "info" }
  return { message: `${completed.map(([name]) => name).join(" + ")} sync completed`, type: "success" }
}

// Syncing the ticket providers. failure is the last sync's, kept until one
// works, so the person can ask the Reeve about it.
export function useProviderSync(refresh: () => Promise<void>) {
  const { baseUrl } = useServer()
  const { addToast } = useToast()
  const [syncing, setSyncing] = useState(false)
  const [failure, setFailure] = useState("")

  const sync = async () => {
    if (syncing) return
    setSyncing(true)
    try {
      const result = await syncBoard(baseUrl)
      await refresh()
      const feedback = providerSyncMessage(result)
      addToast(feedback.message, feedback.type)
      setFailure(feedback.type === "error" ? feedback.message : "")
    } catch (error) {
      if (error instanceof ProviderSyncConflictError) {
        addToast(error.message, "info")
        return
      }
      const message = errorMessage(error, "Provider sync failed")
      addToast(message, "error")
      setFailure(message)
    } finally {
      setSyncing(false)
    }
  }

  return { syncing, failure, dismissFailure: () => setFailure(""), sync }
}
