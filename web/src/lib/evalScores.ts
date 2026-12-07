import { apiFetch } from "./api"
import type { Coverage } from "./evalTrace"
import { okJSON } from "./responseBody"

// A run's eval scores (LEG-934, GET /api/workflow-runs/{run_id}/scores): every
// live score with its evidence, the coverage of what it read and the variant
// the run was observed to run. value and pass are null unless the status is
// scored, so unknown is never shown as a fail. The shapes are
// internal/service/eval_scores_read.go's.

export type ScoreStatus = "pending" | "scored" | "unknown" | "error" | "skipped"
export type ScoreType = "pass" | "ratio" | "label" | "amount"

export type EvalScore = {
  id: number
  run_id: string
  step_path?: string
  attempt?: number
  scorer: string
  scorer_digest: string
  kind: string
  eval: string
  eval_digest: string
  subject_digest: string
  status: ScoreStatus | string
  type: ScoreType | string
  unit?: string
  value: number | null
  label?: string
  pass: boolean | null
  error_code?: string
  reason: string
  // auto, rescore or human.
  by: string
  judge_execution?: string
  tries: number
  pending_since_ms?: number
  scored_ms?: number
  created_ms: number
  updated_ms: number
  evidence: Record<string, unknown>
  coverage: Record<string, Coverage>
  observed_variant: Record<string, unknown> | null
  // A human scorer's score only (LEG-915): the choices it declares now
  // (none when its eval no longer declares it), the one chosen, whether
  // that choice is no longer declared, and the operator's earlier choices,
  // newest first.
  choices?: string[]
  choice?: string
  stale?: boolean
  history?: HumanScoreEntry[]
}

export type HumanScoreEntry = { choice: string; label?: string; pass: boolean | null; scored_ms: number; superseded_at_ms: number }

export type RunScores = { run_id: string; scores: EvalScore[] }

export const fetchRunScores = (baseUrl: string, runId: string) =>
  apiFetch(baseUrl, `/api/workflow-runs/${encodeURIComponent(runId)}/scores`).then(response => okJSON<RunScores>(response))

// HumanScore is the operator's choice for one human scorer of a run (PUT
// /api/workflow-runs/{run_id}/scores/human; only the operator's web token
// may set one).
export type HumanScore = { eval: string; scorer: string; step_path?: string; label: string }

export const setHumanScore = (baseUrl: string, runId: string, score: HumanScore) =>
  apiFetch(baseUrl, `/api/workflow-runs/${encodeURIComponent(runId)}/scores/human`, {
    method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(score),
  }).then(response => okJSON<EvalScore>(response))
