import { useQuery } from "@tanstack/react-query"
import { useState } from "react"
import type { AgentInfo } from "../lib/agentWire"
import { fetchAgentPlugins, type AgentPlugin } from "../lib/plugins"
import { queryKeys } from "../lib/query"
import { useServer } from "./useServer"

const NONE: AgentPlugin[] = []

// The plugins one agent's view offers (none for the Reeve), and the one whose
// page is shown. A failure reads as none: they are beside the agent, never in
// its way.
export function useAgentPlugins(selectedId: string | null, agent: AgentInfo | undefined) {
  const { baseUrl } = useServer()
  const taskId = agent && !agent.reeve ? selectedId : null
  const query = useQuery<AgentPlugin[], Error>({
    queryKey: queryKeys.agentPlugins(baseUrl, taskId ?? ""),
    queryFn: () => fetchAgentPlugins(baseUrl, taskId ?? ""),
    enabled: Boolean(taskId),
    refetchOnMount: "always",
    refetchOnWindowFocus: "always",
  })
  const [opened, setOpened] = useState<{ taskId: string | null; name: string } | null>(null)
  const items = query.data ?? NONE
  const name = opened?.taskId === taskId ? opened?.name : undefined
  return {
    // The header's buttons; none without a plugin.
    buttons: items.length > 0 ? { items, onOpen: (plugin: string) => setOpened({ taskId, name: plugin }) } : undefined,
    shown: items.find((plugin) => plugin.name === name),
    close: () => setOpened(null),
  }
}

export type AgentPlugins = ReturnType<typeof useAgentPlugins>
