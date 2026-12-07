import { apiFetch } from "./api"
import { okJSON } from "./responseBody"

// EvalDiagnostic is one problem of an eval file, anchored in it (as a
// workflow file's diagnostics are).
export interface EvalDiagnostic {
  severity: "error" | "warning"
  message: string
  path?: string
  line: number
  column: number
}

// EvalSummary is an eval as GET /api/evals lists it: valid or not, with its
// kind, subject, variants and tags, and its errors and warnings.
export interface EvalSummary {
  name: string
  path: string
  folder?: string
  valid: boolean
  kind?: "live" | "pure"
  mode?: "rotate" | "shadow"
  subject: { workflow?: string; step?: string; inline?: boolean }
  variants?: string[]
  tags?: string[]
  scorers: number
  cases?: number
  schedule?: string
  digest?: string
  errors: EvalDiagnostic[]
  warnings: EvalDiagnostic[]
  shadows?: string[]
}

export const fetchEvals = (baseUrl: string) =>
  apiFetch(baseUrl, "/api/evals").then(response => okJSON<{ evals: EvalSummary[] | null }>(response)).then(body => body.evals ?? [])

// EvalJudge is an agent tool that can judge a model scorer, as GET
// /api/eval-judges lists it: only tools whose adapters report the Judge
// capability, each with how blind its judge session is (full, or partial
// with the reason it cannot hide everything).
export interface EvalJudge {
  agent: string
  blind: "full" | "partial"
  reason?: string
}

export const fetchEvalJudges = (baseUrl: string) =>
  apiFetch(baseUrl, "/api/eval-judges").then(response => okJSON<{ judges: EvalJudge[] | null }>(response)).then(body => body.judges ?? [])
