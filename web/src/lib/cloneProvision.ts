import { z } from "zod"
import { apiFetch, ok } from "./api"

// What provisioning gave a job clone of the operator's local files: names in
// the repository, never what they hold (GET and POST
// /api/job-clones/{id}/provision; docs/ai/config.md § Local files in clones).
const names = z.array(z.string()).optional().transform((list) => list ?? [])

const viewSchema = z.object({
  clone_id: z.number(),
  // The repository's mode now; "" is off.
  mode: z.enum(["", "on", "strict"]),
  provision: z.object({
    file: z.string().optional(),
    at: z.string(),
    copied: names,
    linked: names,
    kept: names,
    skipped: z.array(z.object({ name: z.string(), why: z.string() })).optional().transform((list) => list ?? []),
    problem: z.string().optional(),
  }).optional(),
  // How the setup's commands ended; absent with none to run.
  commands: z.enum(["running", "ok", "failed"]).optional(),
  // The tasks whose agents were told to run the commands.
  told: names,
})

export type CloneProvisionView = z.infer<typeof viewSchema>

async function read(baseUrl: string, id: number, init?: RequestInit): Promise<CloneProvisionView> {
  const response = await ok(await apiFetch(baseUrl, `/api/job-clones/${id}/provision`, init))
  return viewSchema.parse(await response.json())
}

export function fetchCloneProvision(baseUrl: string, id: number): Promise<CloneProvisionView> {
  return read(baseUrl, id)
}

// Gives the clone the files it lacks, and tells the agents working in it.
export function provisionClone(baseUrl: string, id: number): Promise<CloneProvisionView> {
  return read(baseUrl, id, { method: "POST" })
}
