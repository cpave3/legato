import { useEffect, useRef, useState } from "react"
import { fetchAgentManagedHooks, type AgentManagedHooksView } from "../lib/agentManagedHooks"
import type { WSMessage } from "../lib/agentWire"

type Subscribe = (handler: (message: WSMessage) => void) => () => void

// An agent's managed hooks and their recent runs: read on opening, and
// again each time managed_hook_runs names the agent when subscribe is given
// (the page's WebSocket). It subscribes once per agent, whatever
// subscribe's identity does between renders. refresh reads it again when it
// changes (the agent's activity, say), and so does generation (the
// WebSocket's connectionGeneration), so a run pushed while the page was
// offline is read once it reconnects.
export function useAgentManagedHooks(agentId: string, baseUrl: string, subscribe?: Subscribe | null, refresh?: unknown, generation?: number) {
  const [view, setView] = useState<AgentManagedHooksView | null>(null)
  const [error, setError] = useState<string | null>(null)
  const subscribeRef = useRef(subscribe)
  useEffect(() => { subscribeRef.current = subscribe })
  useEffect(() => {
    let live = true
    const read = () => {
      fetchAgentManagedHooks(baseUrl, agentId)
        .then((got) => { if (live) { setView(got); setError(null) } })
        .catch((err: unknown) => { if (live) setError(err instanceof Error ? err.message : String(err)) })
    }
    read()
    const unsubscribe = subscribeRef.current?.((message) => {
      if (message.type === "managed_hook_runs" && message.task_id === agentId) read()
    })
    return () => { live = false; unsubscribe?.() }
  }, [agentId, baseUrl, refresh, generation])
  return { view, error, loading: view === null && error === null }
}
