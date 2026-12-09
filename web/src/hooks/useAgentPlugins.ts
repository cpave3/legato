import { useQuery } from "@tanstack/react-query"
import { useState } from "react"
import type { AgentInfo } from "../lib/agentWire"
import { entriesOf, fetchAgentPlugins, type AgentPlugin } from "../lib/plugins"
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
  const [opened, setOpened] = useState<{ taskId: string | null; name: string; entry: number } | null>(null)
  const items = query.data ?? NONE
  const current = opened?.taskId === taskId ? opened : null
  const plugin = items.find((item) => item.name === current?.name)
  const entry = plugin && current ? entriesOf(plugin)[current.entry] : undefined
  return {
    // The header's Plugins menu; none without a plugin.
    buttons: items.length > 0 ? { items, onOpen: (name: string, index: number) => setOpened({ taskId, name, entry: index }) } : undefined,
    // The plugin whose page is open, and the entry it was opened from.
    shown: plugin && entry ? { plugin, entry } : undefined,
    close: () => setOpened(null),
  }
}

export type AgentPlugins = ReturnType<typeof useAgentPlugins>
