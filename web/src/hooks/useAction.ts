import { useState } from "react"
import { reasonText } from "../lib/nativeAgentView"

/** A call that may fail, one at a time: its busy state, and why it failed. */
export function useAction() {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  async function run(action: () => Promise<unknown>): Promise<boolean> {
    setBusy(true)
    setError(null)
    try {
      await action()
      return true
    } catch (cause) {
      setError(reasonText(cause))
      return false
    } finally {
      setBusy(false)
    }
  }
  return { busy, error, run }
}
