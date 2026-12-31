import { apiFetch } from "./api"
import { ok } from "./responseBody"

// One model choice an adapter offers ahead of launch.
export interface LaunchModelOption {
  id: string
  label?: string
  provider?: string
  is_default?: boolean
  source?: string
}

// Launch-time model capabilities advertised per adapter by GET /api/adapters
// and by a handoff worker's advert.
export interface AdapterModelCapabilities {
  adapter: string
  supports_selection: boolean
  supports_enumeration: boolean
  allows_custom: boolean
  provider_qualified: boolean
  default_model?: string
  models: LaunchModelOption[]
  providers?: string[]
  untrusted_providers?: string[]
  note?: string
  stale?: boolean
  cached_at?: string
  refreshing?: boolean
}

// The agent tools this Legato can start, and the one it starts when none
// is named (GET /api/adapters).
export interface Adapters {
  adapters: string[]
  default: string
  accounts?: { name: string; label: string; provider: string }[]
  models?: Record<string, AdapterModelCapabilities>
}

// A refused read throws the server's reason, which the spawn dialog shows;
// the other callers fall back to no tools.
export async function fetchAdapters(baseUrl: string, workingDir?: string, options?: { refresh?: boolean }): Promise<Adapters> {
  const params = new URLSearchParams()
  if (workingDir?.trim()) params.set("working_dir", workingDir.trim())
  if (options?.refresh) params.set("refresh", "1")
  const query = params.toString()
  const path = query ? `/api/adapters?${query}` : "/api/adapters"
  const response = await ok(await apiFetch(baseUrl, path))
  const body = await response.json() as Partial<Adapters>
  return {
    adapters: body.adapters ?? [],
    default: body.default ?? "",
    accounts: body.accounts ?? [],
    ...(body.models ? { models: body.models } : {}),
  }
}
