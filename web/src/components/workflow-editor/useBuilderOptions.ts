import { useQuery } from "@tanstack/react-query"
import { useServer } from "../../hooks/useServer"
import { fetchAdapters } from "../../lib/adapters"
import { fetchBoard } from "../../lib/board"
import { builderBots } from "../../lib/chatBots"
import { fetchIntegrations } from "../../lib/integrations"
import { fetchMacroList } from "../../lib/macros"
import { listRepositories } from "../../lib/repositories"

async function quiet<T>(read: () => Promise<T>, fallback: T): Promise<T> {
  try { return await read() } catch { return fallback }
}

// useBuilderOptions is what the builder's pickers offer: this Legato's
// macros, agent tools with their tiers, board columns and chat bots. Each is left
// empty when it can't be read; a value can still be typed.
export function useBuilderOptions() {
  const { baseUrl } = useServer()
  const query = useQuery({
    queryKey: [baseUrl, "workflow-builder-options"],
    queryFn: async () => {
      const [macros, adapters, board, repositories, integrations] = await Promise.all([
        quiet(() => fetchMacroList(baseUrl), null),
        quiet(() => fetchAdapters(baseUrl), { adapters: [], default: "" }),
        quiet(() => fetchBoard(baseUrl), null),
        quiet(() => listRepositories(baseUrl), []),
        quiet(() => fetchIntegrations(baseUrl), null),
      ])
      return {
        macros: (macros?.macros ?? []).map(macro => macro.name),
        agents: adapters.adapters,
        tiers: Object.fromEntries(Object.entries(macros?.tiers ?? {}).map(([agent, tiers]) => [agent, tiers.map(tier => tier.name)])),
        columns: (board?.columns ?? []).map(column => column.name),
        repositories: [...new Set(repositories.map(repository => repository.repo).filter(Boolean))],
        bots: builderBots(integrations?.chat_bots),
      }
    },
    staleTime: 60_000,
  })
  return query.data
}
