import { apiFetch } from "./api"
import { ok, okJSON } from "./responseBody"
import type { WorkflowDefinition } from "./workflow"

// Review presets (LEG-1079): GET /api/settings/review-presets, and a saved
// preset written as YAML (PUT …/{name} {yaml}) or removed (DELETE).

export type ReviewPresetSource = "builtin" | "config" | "saved"

export interface ReviewPreset {
  name: string
  description?: string
  extends?: string
  source: ReviewPresetSource
  // Whether a loop can open with it; reason says why not.
  valid: boolean
  reason?: string
  // The resolved preset's sha256 digest, when valid.
  digest?: string
  // Its config.yaml entry without the name; a built-in's stages in full.
  yaml: string
}

export interface ReviewPresetListing {
  // The preset a loop that names none opens with (review_passes.preset).
  default: string
  presets: ReviewPreset[]
}

const path = "/api/settings/review-presets"

export async function listReviewPresets(baseUrl: string): Promise<ReviewPresetListing> {
  const body = await okJSON<Partial<ReviewPresetListing>>(await apiFetch(baseUrl, path))
  return { default: typeof body?.default === "string" ? body.default : "", presets: Array.isArray(body?.presets) ? body.presets : [] }
}

// saveReviewPreset saves a preset written as YAML; a refusal throws the
// server's reason. With create, only a new one: a saved preset of the name
// is refused (If-None-Match: *, 409) rather than replaced.
export async function saveReviewPreset(baseUrl: string, name: string, yaml: string, { create = false } = {}): Promise<ReviewPreset> {
  return okJSON<ReviewPreset>(await apiFetch(baseUrl, `${path}/${encodeURIComponent(name)}`, {
    method: "PUT",
    headers: { "Content-Type": "application/json", ...(create ? { "If-None-Match": "*" } : {}) },
    body: JSON.stringify({ yaml }),
  }))
}

export async function deleteReviewPreset(baseUrl: string, name: string): Promise<void> {
  await ok(await apiFetch(baseUrl, `${path}/${encodeURIComponent(name)}`, { method: "DELETE" }))
}

// defaultProblem says why the default preset cannot be used, or "" when it
// can.
export function defaultProblem(listing: ReviewPresetListing): string {
  const preset = listing.presets.find((p) => p.name.toLowerCase() === listing.default.toLowerCase())
  if (!preset) return `The default preset ${listing.default} is not there`
  return preset.valid ? "" : `The default preset ${listing.default} cannot be used${preset.reason ? `: ${preset.reason}` : ""}`
}

// usablePresets are the presets a loop can open with, the default first.
export function usablePresets(listing: ReviewPresetListing): ReviewPreset[] {
  const valid = listing.presets.filter((p) => p.valid)
  const isDefault = (p: ReviewPreset) => p.name.toLowerCase() === listing.default.toLowerCase()
  return [...valid.filter(isDefault), ...valid.filter((p) => !isDefault(p))]
}

// shortDigest is a digest as a row shows it: its first 12 hex characters.
export function shortDigest(digest: string | undefined): string {
  return (digest ?? "").replace(/^sha256:/, "").slice(0, 12)
}

// isReviewPresetInput says whether a workflow's input chooses the review
// preset: the built-in review-loop's preset, which a picker offers.
export function isReviewPresetInput(definition: Pick<WorkflowDefinition, "name">, key: string): boolean {
  return definition.name === "review-loop" && key === "preset"
}
