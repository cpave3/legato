import { useEffect } from "react"
import type { AgentInfo } from "../../lib/agentWire"

// The selected agent leaves view once it stops running, unless its swarm's
// conductor takes its place (useSwarmInView).
export function useDeselectEnded(selectedId: string | null, agent: AgentInfo | undefined, conductor: AgentInfo | undefined, deselect: () => void) {
  useEffect(() => {
    if (selectedId && agent && agent.status !== "running" && !conductor) deselect()
  }, [selectedId, agent, conductor, deselect])
}
