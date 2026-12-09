import { apiFetch } from "./api"
import { ok } from "./responseBody"

// The agent tools this Legato can start, and the one it starts when none
// is named (GET /api/adapters).
export interface Adapters {
  adapters: string[]
  default: string
  accounts?: { name: string; label: string; provider: string }[]
}

// A refused read throws the server's reason, which the spawn dialog shows;
// the other callers fall back to no tools.
export async function fetchAdapters(baseUrl: string): Promise<Adapters> {
  const response = await ok(await apiFetch(baseUrl, "/api/adapters"))
  const body = await response.json() as Partial<Adapters>
  return { adapters: body.adapters ?? [], default: body.default ?? "", accounts: body.accounts ?? [] }
}
