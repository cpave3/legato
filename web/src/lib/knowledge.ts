import { apiFetch } from "./api"
import { okJSON } from "./responseBody"

// KnowledgeHealth is GET /api/knowledge/health: the state probed now
// (off, vault_not_set, vault_missing, root_missing, not_writable, ok, or
// another the driver gives with its detail), and the last scan of the root
// as the database records it. The scan's fields are null before the first
// scan, or while the root can be read.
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
}

export async function fetchKnowledgeHealth(baseUrl: string): Promise<KnowledgeHealth> {
  return okJSON<KnowledgeHealth>(await apiFetch(baseUrl, "/api/knowledge/health"))
}
