import { useEffect, useRef } from "react"
import { usePageInView } from "../../hooks/usePageInView"
import { useWebSocket } from "../../hooks/useWebSocket"

// Streams the terminals of the agents named, only while the page is in view
// and connected.
export function useTerminalStreams(agentIds: string[]) {
  const { send, connected, connectionGeneration } = useWebSocket()
  const inView = usePageInView()
  const subscribed = useRef<Set<string>>(new Set())

  useEffect(() => {
    if (!connected || !inView) return
    const next = new Set(agentIds)
    for (const id of subscribed.current) {
      if (!next.has(id)) send({ type: "unsubscribe_agent", agent_id: id })
    }
    for (const id of next) {
      if (!subscribed.current.has(id)) send({ type: "subscribe_agent", agent_id: id })
    }
    subscribed.current = next
    return () => {
      for (const id of next) send({ type: "unsubscribe_agent", agent_id: id })
      subscribed.current = new Set()
    }
  }, [connected, connectionGeneration, inView, agentIds, send])
}
