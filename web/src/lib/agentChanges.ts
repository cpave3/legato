import { apiFetch } from "./api"
import { ok } from "./responseBody"

// What an agent's work has changed in its checkout, read by the server each
// time it is asked (GET /api/agents/{task_id}/changes).

// What the changes are compared with: where the branch left the repository's
// base branch, or the commit checked out when Legato started the agent.
export type ChangesFrom = "base" | "start"

export type ChangedFileStatus = "added" | "modified" | "deleted" | "renamed" | "untracked"

export interface ChangedFile {
  path: string
  old_path?: string
  status: ChangedFileStatus
  added: number
  removed: number
  binary?: boolean
}

export interface ChangesTotals {
  files: number
  added: number
  removed: number
}

export interface ChangesList extends ChangesTotals {
  changes: ChangedFile[]
}

export interface ChangesCommit {
  sha: string
  subject: string
  time: string
}

export interface AgentChanges {
  task_id: string
  from: ChangesFrom
  // Why there is nothing to show: away, no_checkout, no_base, no_start or time_limit.
  unavailable?: { reason: string; message: string }
  start?: string
  pull_request?: { repo: string; number: number; url?: string; branch?: string }
  branch?: string
  head?: string
  base?: string
  base_ref?: string
  totals: ChangesTotals
  committed: ChangesList
  uncommitted: ChangesList
  commits: ChangesCommit[]
  truncated: boolean
}

export async function fetchAgentChanges(baseUrl: string, taskId: string, from: ChangesFrom): Promise<AgentChanges> {
  return (await ok(await apiFetch(baseUrl, `/api/agents/${encodeURIComponent(taskId)}/changes?from=${from}`))).json()
}

export const shortCommit = (sha: string | undefined) => (sha ?? "").slice(0, 7)

// The one letter git uses for what happened to a file.
export const statusMark: Record<ChangedFileStatus, string> = { added: "A", modified: "M", deleted: "D", renamed: "R", untracked: "?" }

// "7 files, 283 lines added, 58 removed"
export function totalsInWords({ files, added, removed }: ChangesTotals): string {
  return `${files} ${files === 1 ? "file" : "files"}, ${added} ${added === 1 ? "line" : "lines"} added, ${removed} removed`
}

// The totals when they are known: null while they are not, or cannot be read.
export const knownTotals = (changes: AgentChanges | null): ChangesTotals | null => (changes && !changes.unavailable ? changes.totals : null)
