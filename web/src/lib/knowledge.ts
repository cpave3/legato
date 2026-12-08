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
// not_logged_in, not_set_up, another_sync, auth_failing, not_installed,
// needs_confirmation or stopped; retry_offered says whether to offer Try
// again. vault is the vault as typed, which a confirmation saves;
// duplicate is another sync of it that Legato found; needs_confirmation
// says whether to ask the operator to confirm the Obsidian app, which
// knows the vaults in known.
export interface KnowledgeSync {
  enabled: boolean
  state: string
  detail: string
  since: string | null
  last_synced_at: string | null
  retry_offered: boolean
  vault: string
  duplicate: KnowledgeSyncDuplicate | null
  needs_confirmation: boolean
  known: KnowledgeSyncKnown[]
}

// KnowledgeSyncDuplicate is another sync of the vault: kind is ob, native,
// flatpak, snap or unsupported; path is "" when there is none to name.
export interface KnowledgeSyncDuplicate {
  kind: string
  path: string
  detected_at: string
}

// KnowledgeSyncKnown is an install of the Obsidian app that knows a vault
// overlapping Legato's; error says why its vaults cannot be read, and path
// is then its config folder.
export interface KnowledgeSyncKnown {
  kind: string
  path: string
  unresolvable: boolean
  error: string
}

export async function fetchKnowledgeHealth(baseUrl: string): Promise<KnowledgeHealth> {
  return okJSON<KnowledgeHealth>(await apiFetch(baseUrl, "/api/knowledge/health"))
}

// retryKnowledgeSync asks the Legato that runs ob to try again.
export async function retryKnowledgeSync(baseUrl: string): Promise<void> {
  await ok(await apiFetch(baseUrl, "/api/knowledge/sync/retry", { method: "POST" }))
}

// confirmDesktopApp saves the vault, as typed, as the one the operator
// confirmed the Obsidian app on this machine will not sync too. "pinned"
// when config.yaml sets the confirmation, which only the file can change.
export async function confirmDesktopApp(baseUrl: string, vault: string): Promise<"saved" | "pinned"> {
  const response = await apiFetch(baseUrl, "/api/config/settings/knowledge.obsidian.desktop_confirmed", {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ value: vault }),
  })
  if (response.status === 409) return "pinned"
  await ok(response)
  return "saved"
}
