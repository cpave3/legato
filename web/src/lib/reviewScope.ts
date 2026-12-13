import { apiFetch } from "./api"
import { okJSON } from "./responseBody"

// The review scope preview (LEG-1078): what a review pass would start
// with, from the deterministic review stages only, through the engine's
// own start. GET /api/review-loops/{loop}/scope previews a loop's next
// pass; GET /api/review-scope?repo&pr a first pass of a pull request's
// stack (or of it alone), from a throwaway clone. Neither starts a
// reviewer or records anything.

export interface ReviewScopePR {
  number: number
  branch: string
  base: string
  head_sha: string
  base_sha?: string
  title: string
  url?: string
}

// The manifest's parts the preview reads; the rest is shown as JSON.
export interface ReviewScopeManifest {
  preset?: string
  digest?: string
  skip?: { skipped?: boolean; module?: string; reason?: string }
  baseline?: { pass: number; module?: string }
  widening?: { full?: boolean; reasons?: { module: string; reason: string }[] }
  files?: unknown[]
  partition?: { group: string; prs: number[]; paths: string[] }[]
  prompt?: { sections?: { module: string; bytes: number }[]; bytes?: number; sha256?: string }
  [key: string]: unknown
}

export interface ReviewScopePreview {
  repo: string
  loop_id?: string
  task_id?: string
  pass: number
  prs: ReviewScopePR[] | null
  preset: string
  preset_digest: string
  preset_override?: boolean
  skipped?: boolean
  manifest: ReviewScopeManifest
  prompt?: string
}

// What a preview is of: a loop's next pass, or a pull request's first.
export type ReviewScopeTarget =
  | { kind: "loop"; loopId: string }
  | { kind: "pr"; repo: string; pr: number; scope?: "stack" | "pr" }

export function reviewScopeKey(target: ReviewScopeTarget): string {
  return target.kind === "loop" ? `loop:${target.loopId}` : `pr:${target.repo}#${target.pr}:${target.scope ?? "stack"}`
}

// reviewScopePath is the preview's address, with preset when one is asked
// for in place of the loop's (or review_passes.preset).
export function reviewScopePath(target: ReviewScopeTarget, preset = ""): string {
  const query = new URLSearchParams()
  let path: string
  if (target.kind === "loop") {
    path = `/api/review-loops/${encodeURIComponent(target.loopId)}/scope`
  } else {
    path = "/api/review-scope"
    query.set("repo", target.repo)
    query.set("pr", String(target.pr))
    if (target.scope) query.set("scope", target.scope)
  }
  if (preset) query.set("preset", preset)
  const q = query.toString()
  return q ? `${path}?${q}` : path
}

export async function fetchReviewScope(baseUrl: string, target: ReviewScopeTarget, preset = ""): Promise<ReviewScopePreview> {
  return okJSON<ReviewScopePreview>(await apiFetch(baseUrl, reviewScopePath(target, preset)))
}

// stageLines says what each deterministic stage decided, one line each.
export function stageLines(preview: ReviewScopePreview): string[] {
  const m = preview.manifest ?? {}
  if (preview.skipped) {
    return [`Skip: ${m.skip?.module ?? "a Skip module"} skips this pass${m.skip?.reason ? `: ${m.skip.reason}` : ""}. No reviewer would run; the approval is carried to the new heads.`]
  }
  const lines: string[] = []
  const baseline = m.baseline?.pass ?? 0
  lines.push(baseline === 0 ? `Baseline: none, reviewed in full${m.baseline?.module ? ` (${m.baseline.module})` : ""}` : `Baseline: pass ${baseline}${m.baseline?.module ? ` (${m.baseline.module})` : ""}`)
  for (const r of m.widening?.full ? m.widening.reasons ?? [] : []) lines.push(`Widened to a full review by ${r.module}: ${r.reason}`)
  if ((m.files ?? []).length > 0) lines.push(`Files: ${m.files!.length} annotated`)
  for (const g of m.partition ?? []) lines.push(`Group ${g.group}: ${g.prs.map(n => `#${n}`).join(", ")}`)
  const prompt = m.prompt
  if (prompt) lines.push(`Prompt: ${prompt.sections?.length ?? 0} sections, ${prompt.bytes ?? 0} bytes`)
  return lines
}
