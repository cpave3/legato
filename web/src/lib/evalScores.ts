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
  // A precision scorer (LEG-1090): a human ratio scorer the operator scores
  // by marking each captured review finding in its scope real or false.
  marks_findings?: boolean
  findings?: ReviewFinding[]
}

// value is a precision score's, a share; a choice has none.
export type HumanScoreEntry = { choice: string; label?: string; pass: boolean | null; value?: number; scored_ms: number; superseded_at_ms: number }

// ReviewFinding is one finding a trial's review captured, with the
// operator's mark (none while unmarked). step_path, effect and index name
// it; digest is the finding as captured.
export type FindingMarkValue = "real" | "false"
export type ReviewFinding = {
  step_path: string
  effect: string
  index: number
  digest: string
  pr?: number
  title: string
  body?: string
  path?: string
  line?: number
  start_line?: number
  mark?: FindingMarkValue | string
}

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

// FindingMark is the operator's mark of one captured review finding (PUT
// /api/workflow-runs/{run_id}/scores/findings; only the operator's web token
// may set one). digest refuses a finding captured again since it was read.
export type FindingMark = { step_path: string; effect: string; index: number; digest?: string; mark: FindingMarkValue }

export const markFinding = (baseUrl: string, runId: string, mark: FindingMark) =>
  apiFetch(baseUrl, `/api/workflow-runs/${encodeURIComponent(runId)}/scores/findings`, {
    method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify(mark),
  }).then(response => okJSON<ReviewFinding>(response))
