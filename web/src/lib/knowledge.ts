import { apiFetch } from "./api"
import { ok, okJSON } from "./responseBody"

// KnowledgeHealth is GET /api/knowledge/health: the state probed now
// (off, vault_not_set, vault_missing, root_missing, not_writable, ok, or
// another the driver gives with its detail), and the last scan of the root
// as the database records it. The scan's fields are null before the first
// scan, or while the root can be read. sync is Obsidian Sync, run by Legato.
export interface KnowledgeHealth {
  configured: boolean
  driver: string
  vault: string
  folder: string
  root: string
  state: string
  detail: string
  last_scan_at: string | null
  page_count: number | null
  conflicted: number | null
  unavailable_since: string | null
  error: string | null
  sync: KnowledgeSync
}

// KnowledgeSync is how Obsidian Sync, run by Legato on its host, stands:
// enabled is the switch; state is running, synced, restarting,
// not_logged_in, not_set_up, another_sync, auth_failing, not_installed or
// stopped; retry_offered says whether to offer Try again.
export interface KnowledgeSync {
  enabled: boolean
  state: string
  detail: string
  since: string | null
  last_synced_at: string | null
  retry_offered: boolean
}

export async function fetchKnowledgeHealth(baseUrl: string): Promise<KnowledgeHealth> {
  return okJSON<KnowledgeHealth>(await apiFetch(baseUrl, "/api/knowledge/health"))
}

// retryKnowledgeSync asks the Legato that runs ob to try again.
export async function retryKnowledgeSync(baseUrl: string): Promise<void> {
  await ok(await apiFetch(baseUrl, "/api/knowledge/sync/retry", { method: "POST" }))
}
