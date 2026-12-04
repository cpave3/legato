import { z } from "zod"
import { apiFetch } from "./api"
import { ok } from "./responseBody"

// How the operator's clone hook last ran on a job clone: its state, exit code
// and the names of the files it gave, never what they hold (GET and POST
// /api/job-clones/{id}/hook; docs/ai/config.md § Clone hooks). Its output,
// which may echo a secret, is read apart, only when asked (…/hook/log).
const names = z.array(z.string()).optional().transform((list) => list ?? [])

const recordSchema = z.object({
  state: z.enum(["ok", "failed", "timed_out", "files_skipped", "not_run"]),
  event: z.enum(["create", "again"]),
  exit_code: z.number(),
  started_at: z.string(),
  duration_ms: z.number(),
  placed: names,
  skipped: z.array(z.object({ name: z.string(), why: z.string() })).optional().transform((list) => list ?? []),
  problem: z.string().optional(),
})

const viewSchema = z.object({
  clone_id: z.number(),
  repo: z.string(),
  // The repository has a hook now.
  configured: z.boolean(),
  on_failure: z.string().optional(),
  record: recordSchema.optional(),
  has_log: z.boolean(),
  // The tasks whose agents were told it ran again.
  told: names,
})

export type CloneHookView = z.infer<typeof viewSchema>
export type CloneHookRecord = z.infer<typeof recordSchema>

async function read(baseUrl: string, id: number, init?: RequestInit): Promise<CloneHookView> {
  const response = await ok(await apiFetch(baseUrl, `/api/job-clones/${id}/hook`, init))
  return viewSchema.parse(await response.json())
}

export function fetchCloneHook(baseUrl: string, id: number): Promise<CloneHookView> {
  return read(baseUrl, id)
}

// Runs the hook again on the host, and tells the agents working in the clone.
export function runCloneHook(baseUrl: string, id: number): Promise<CloneHookView> {
  return read(baseUrl, id, { method: "POST" })
}

// What the hook last printed. It may hold a secret: shown only when asked.
export async function fetchCloneHookLog(baseUrl: string, id: number): Promise<string> {
  const response = await ok(await apiFetch(baseUrl, `/api/job-clones/${id}/hook/log`))
  return response.text()
}
