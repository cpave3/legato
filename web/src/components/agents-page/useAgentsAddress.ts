import { useCallback, useEffect, useMemo, useState } from "react"
import { useSearchParams } from "react-router-dom"
import type { AgentInfo } from "../../lib/agentWire"
import type { EnsembleLayout } from "../AgentEnsemble"

// What the Agents page's address says: the view, and the workflow run the
// page was opened from.
export function useAgentsAddress() {
  const [searchParams, setSearchParams] = useSearchParams()
  const linkedTask = searchParams.get("task")
  const workflowRun = searchParams.get("workflow") ?? undefined
  // The ensemble shows every agent at once, in place of the list and the one
  // agent in view. It is part of the address, so Back returns to it; its
  // graph has an address of its own (?view=graph), to link to.
  const view = searchParams.get("view")
  const graph = view === "graph"
  const ensemble = view === "ensemble" || graph
  // A run page's Show on agents graph names the agent and its run.
  const graphFocus = useMemo(() => graph && (linkedTask || workflowRun)
    ? { agentId: linkedTask ?? undefined, runId: workflowRun }
    : null, [graph, linkedTask, workflowRun])
  const showEnsemble = useCallback((show: boolean) => {
    const next = new URLSearchParams(searchParams)
    if (show) next.set("view", "ensemble")
    else next.delete("view")
    setSearchParams(next)
  }, [searchParams, setSearchParams])
  const followLayout = useCallback((layout: EnsembleLayout) => {
    const next = new URLSearchParams(searchParams)
    next.set("view", layout === "graph" ? "graph" : "ensemble")
    setSearchParams(next, { replace: true })
  }, [searchParams, setSearchParams])
  // An absent parameter means All, an empty value means Ungrouped.
  const groupFilter = searchParams.get("group")
  const setGroupFilter = (group: string | null) => {
    const next = new URLSearchParams(searchParams)
    if (group === null) next.delete("group")
    else next.set("group", group)
    setSearchParams(next, { replace: true })
  }
  return { workflowRun, graph, ensemble, graphFocus, showEnsemble, followLayout, groupFilter, setGroupFilter }
}

// Treats ?task= as a one-shot deep link: selects it once, then clears the
// param so it doesn't reassert on every agents update and fight sidebar
// selection. &artifact= names something that agent showed (the TUI links to
// it, since it cannot draw it): it is answered, for the artifact panel, until
// it is taken.
export function useAgentLink(agents: AgentInfo[], select: (taskId: string) => void) {
  const [searchParams, setSearchParams] = useSearchParams()
  const linkedTask = searchParams.get("task")
  const [artifact, setArtifact] = useState<{ agentId: string; itemId: string } | null>(null)
  useEffect(() => {
    if (!linkedTask || !agents.some((agent) => agent.task_id === linkedTask)) return
    const linkedItem = searchParams.get("artifact")
    if (linkedItem) setArtifact({ agentId: linkedTask, itemId: linkedItem })
    select(linkedTask)
    const next = new URLSearchParams(searchParams)
    next.delete("task")
    next.delete("artifact")
    setSearchParams(next, { replace: true })
  }, [agents, linkedTask, select, searchParams, setSearchParams])
  const taken = useCallback(() => setArtifact(null), [])
  return { artifact, taken }
}
