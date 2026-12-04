import { useEffect, useState } from "react"
import type { AgentInfo } from "../../lib/agentWire"

// What the list says while the server is lost: when it was last current,
// and how to try again; undefined while connected.
export function useStaleList(agents: AgentInfo[], lost: boolean, onRetry: () => void) {
  const [asOf, setAsOf] = useState<Date | null>(null)
  useEffect(() => {
    if (!lost) setAsOf(new Date())
  }, [agents, lost])
  return lost ? { asOf, onRetry } : undefined
}
