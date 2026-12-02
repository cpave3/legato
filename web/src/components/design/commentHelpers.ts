import { useState, type KeyboardEvent } from "react"
import type { DesignComment } from "../../lib/design"

export function submitOnModEnter(event: KeyboardEvent<HTMLTextAreaElement>, submit: () => void) {
  if (event.key !== "Enter" || (!event.metaKey && !event.ctrlKey)) return
  event.preventDefault()
  submit()
}

/** A call that may fail, with its busy state and error, for a form. */
export function useAction() {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  async function run(action: () => Promise<void>): Promise<boolean> {
    setBusy(true)
    setError(null)
    try {
      await action()
      return true
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause))
      return false
    } finally {
      setBusy(false)
    }
  }
  return { busy, error, run }
}

/** Open first, then newest first: what still asks for the agent's work. */
export function orderComments(comments: DesignComment[]): DesignComment[] {
  return [...comments].sort((a, b) => Number(!!a.resolved_at) - Number(!!b.resolved_at) || b.created_at.localeCompare(a.created_at))
}
