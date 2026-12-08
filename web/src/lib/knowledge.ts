import { apiFetch } from "./api"
import { jsonOrNull, ok, okJSON, serverError } from "./responseBody"

// KnowledgeHealth is GET /api/knowledge/health: the state probed now
// (off, vault_not_set, vault_missing, root_missing, not_writable, ok, or
// another the driver gives with its detail), and the last scan of the root
// as the database records it. The scan's fields are null before the first
// scan, or while the root can be read. sync is Obsidian Sync, run by Legato;
// ob is its command, null while Legato does not run it.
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
  ob: KnowledgeOb | null
}

// KnowledgeOb is ob (obsidian-headless) as Legato's host has it: found on
// Legato's PATH, the version npm lists, the version Legato was tested
// with, and whether npm and Node 22 or newer are there to install it.
export interface KnowledgeOb {
  found: boolean
  path: string
  version: string
  tested: string
  npm_found: boolean
  node_ok: boolean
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

// ObInstalled is an install of ob that ran: on_path says whether Legato
// finds it now; when not, message says which folder to add to its PATH.
export interface ObInstalled {
  installed: true
  on_path: boolean
  version?: string
  message?: string
  bin_dir?: string
}

// ObInstallFailure is a refused or failed install, with the command to run
// by hand and npm's own error line when npm ran.
export type ObInstallFailure = Error & { command?: string; npmError?: string }

// installOb has Legato's host run npm install for the tested ob, and waits
// for it.
export async function installOb(baseUrl: string): Promise<ObInstalled> {
  const response = await apiFetch(baseUrl, "/api/knowledge/ob/install", { method: "POST" })
  if (response.ok) return response.json() as Promise<ObInstalled>
  const body = await jsonOrNull(response.clone())
  const failure: ObInstallFailure = await serverError(response)
  if (body && typeof body.command === "string") failure.command = body.command
  if (body && typeof body.npm_error === "string") failure.npmError = body.npm_error
  throw failure
}
