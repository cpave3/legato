import { useQuery } from "@tanstack/react-query"
import { useServer } from "./useServer"
import { apiFetch } from "../lib/api"
import type { AgentInfo } from "../lib/agentWire"
import { queryKeys } from "../lib/query"

async function fetchAgentsList(baseUrl: string, signal?: AbortSignal): Promise<AgentInfo[]> {
  const response = await apiFetch(baseUrl, "/api/agents", { signal })
  if (!response.ok) {
    const text = (await response.text().catch(() => "")).trim()
    throw new Error(text || `server returned ${response.status}`)
  }
  return await response.json() as AgentInfo[]
}

// usePaletteAgents reads the shared /api/agents query cache lazily while the
// command palette is open. Opening from /agents or after an agent_list push
// hits warm cache at once; opening elsewhere fetches once on demand, keeping
// idle pages free of /api/agents traffic.
export function usePaletteAgents(open: boolean) {
  const { baseUrl } = useServer()
  const query = useQuery({
    queryKey: queryKeys.agents(baseUrl),
    queryFn: ({ signal }) => fetchAgentsList(baseUrl, signal),
    enabled: open,
  })
  return {
    agents: query.data ?? [],
    hasData: query.data !== undefined,
    loading: open && query.isPending && query.data === undefined,
    error: query.error instanceof Error ? query.error.message : query.error ? String(query.error) : "",
    dataUpdatedAt: query.dataUpdatedAt,
    refetch: () => void query.refetch(),
  }
}
