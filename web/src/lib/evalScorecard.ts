import { apiFetch } from "./api"
import type { EvalDiagnostic, EvalSummary } from "./evals"
import { okJSON } from "./responseBody"

// An eval's page (LEG-914): the eval itself, its scorecard, its trials and
// a re-score of its runs. The shapes are internal/service/eval_scorecard.go's
// and internal/server/evals.go's.

// EvalDetail is one eval as GET /api/evals/{name} gives it.
export interface EvalDetail extends EvalSummary {
  diagnostics: EvalDiagnostic[]
  scorer_digests?: Record<string, string>
  // definition is the eval as written; a pure eval's repeats is what Run
  // eval counts its cells by.
  definition?: { repeats?: number }
}

export interface ScorecardScorer {
  name: string
  kind: string
  type: string
  unit?: string
  at?: string
  labels?: string[]
  digest: string
}

export interface ScorecardVariant {
  agent?: string
  tier?: string
  model?: string
  account?: string
  profile?: string
  // review_preset is the review preset the run's variant named (LEG-1095).
  review_preset?: string
  // stage is the stage of a staged eval the row's runs ran in.
  stage?: string
  observed: boolean
  label: string
}

// ScorecardCell is one scorer's scores in a row: n scored, of which passed
// and failed had a pass. pending, unknown, errors and skipped did not score
// and are never fails. thin is n below 3.
export interface ScorecardCell {
  scorer: string
  n: number
  passed: number
  failed: number
  pass_rate: number | null
  mean: number | null
  min: number | null
  max: number | null
  labels?: Record<string, number>
  pending: number
  unknown: number
  errors: number
  skipped: number
  thin: boolean
}

// ScorecardMedian is a cost's median over the n of `of` runs that captured
// it; partial runs are left out of it and counted.
export interface ScorecardMedian {
  value: number | null
  n: number
  partial: number
  of: number
}

export interface ScorecardCost {
  wall_s: ScorecardMedian
  working_s: ScorecardMedian
  tokens: ScorecardMedian
  cost_usd: ScorecardMedian
  tool_calls: ScorecardMedian
  retries: ScorecardMedian
}

export interface ScorecardRow {
  variant: ScorecardVariant
  assigned?: string[]
  runs: number
  cells: ScorecardCell[]
  cost: ScorecardCost
}

export interface ScorecardVersion {
  subject_digest: string
  first_at: string
  last_at: string
  runs: number
  cells: ScorecardCell[]
}

export interface ScorecardRunNote {
  run_id: string
  assigned?: string
  observed: string
  reason: string
}

// ShadowReviewCounts are shadow reviews' outcomes counted: the shadow's
// findings by label, and the real loops' findings it matched or missed
// (LEG-1093).
export interface ShadowReviewCounts {
  confirmed_by_reviewer: number
  fixed_by_author: number
  raised_by_person: number
  unconfirmed: number
  matched: number
  missed: number
}

// ScorecardShadowReviews are one variant's scored shadow reviews: confirmed
// is the share of its findings something confirmed, recall the share of
// the real findings it matched, each null with nothing to share; thin is
// fewer than MIN_N shadow reviews. outcomes are each review's, newest
// first, with its evidence.
export interface ScorecardShadowReviews {
  variant: string
  preset?: string
  reviews: number
  counts: ShadowReviewCounts
  confirmed: number | null
  recall: number | null
  thin: boolean
  outcomes: { trial_id: string; loop_id: string; loop_outcome: string; scored_ms: number; evidence: unknown }[]
}

export interface EvalScorecard {
  eval: string
  definition_missing: boolean
  valid: boolean
  workflow?: string
  digest?: string
  subject_digest: string
  scorers: ScorecardScorer[]
  rows: ScorecardRow[]
  totals: ScorecardRow
  versions: ScorecardVersion[]
  not_counted: ScorecardRunNote[]
  // shadow_reviews are an eval of review-loop's shadow reviews by variant
  // (LEG-1093); an older server sends none.
  shadow_reviews?: ScorecardShadowReviews[]
  options: { variants: string[]; agent_tools: string[]; tool_versions: string[]; modes: string[]; stages?: string[] }
  // gates are a staged eval's decided gates, the newest first.
  gates?: ScorecardGate[]
  truncated: boolean
}

// GateVerdict is what a staged eval's gate decided for one variant of the
// stage before: whether it went on, and why not (or why the baseline went
// on regardless), with the means the gate read.
export interface GateVerdict {
  variant: string
  passed: boolean
  baseline?: boolean
  reason?: string
  means?: Record<string, number | null>
  n?: Record<string, number>
}

// ScorecardGate is one stage's gate, decided for one run of the eval.
export interface ScorecardGate {
  due_at: string
  stage: string
  after: string
  decided_ms: number
  verdicts: GateVerdict[]
}

// ScorecardFilter is what the scorecard route takes; empty is any.
// subject_digest "newest" is the newest version with scored runs.
export interface ScorecardFilter {
  subject_digest?: string
  tool_version?: string
  mode?: string
  variant?: string
  agent_tool?: string
  stage?: string
  since?: string
}

export function scorecardQuery(filter: ScorecardFilter): string {
  const params = new URLSearchParams()
  for (const [key, value] of Object.entries(filter)) if (value) params.set(key, value)
  return params.toString()
}

export interface EvalTrial {
  id: string
  eval: string
  eval_digest: string
  mode: string
  variant: string
  primary_run_id?: string
  due_at?: string
  run_id?: string
  status: "pending" | "applied" | "mixed" | "skipped" | "unscored" | string
  // run_status is its run's status, absent for a trial with no run.
  run_status?: string
  reason?: string
  created_ms: number
  updated_ms: number
  // A pure trial's case and repeat (LEG-927).
  case?: string
  repeat?: number
  // over_budget: the eval's own trial and token caps do not hold it (run
  // with --over-budget, or released).
  over_budget?: boolean
  // stage is a staged eval's trial's stage.
  stage?: string
}

// EvalRescorePlan is what a re-score will write, counted first.
export interface EvalRescorePlan {
  eval: string
  since?: string
  until?: string
  scorers: string[]
  runs: number
  scores: number
  judgements: number
  kept: number
}

export interface EvalRescoreResult {
  plan: EvalRescorePlan
  scored: number
  unknown: number
  errors: number
  pending: number
  skipped: number
}

// MIN_N is the fewest scores a cell needs to stand on its own (the
// service's MinScorecardN); a thinner cell is dimmed and says so.
export const MIN_N = 3

// UNKNOWN_TIER is an observed tier Legato did not record: an agent started
// before launch tiers were kept (service.UnknownTier).
export const UNKNOWN_TIER = "?"

export const shortDigest = (digest: string) => digest.replace(/^sha256:/, "").slice(0, 12)

const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? "" : "s"}`

// rescoreSummary is what a re-score wrote, in a line.
export function rescoreSummary(result: EvalRescoreResult): string {
  const parts = [`${result.scored} scored`]
  if (result.unknown) parts.push(`${result.unknown} unknown`)
  if (result.errors) parts.push(plural(result.errors, "error"))
  if (result.pending) parts.push(`${result.pending} pending`)
  if (result.skipped) parts.push(`${result.skipped} skipped`)
  return `Re-scored: ${parts.join(", ")}.`
}

const evalPath = (name: string) => `/api/evals/${encodeURIComponent(name)}`

export const fetchEval = (baseUrl: string, name: string) =>
  apiFetch(baseUrl, evalPath(name)).then(response => okJSON<EvalDetail>(response))

export const fetchEvalScorecard = (baseUrl: string, name: string, query: string) =>
  apiFetch(baseUrl, `${evalPath(name)}/scorecard${query ? `?${query}` : ""}`).then(response => okJSON<EvalScorecard>(response))

export const fetchEvalTrials = (baseUrl: string, name: string) =>
  apiFetch(baseUrl, `${evalPath(name)}/trials`).then(response => okJSON<{ trials: EvalTrial[] | null }>(response)).then(body => body.trials ?? [])

const rescoreInit = (since?: string): RequestInit => ({ method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(since ? { since } : {}) })

export const previewEvalRescore = (baseUrl: string, name: string, since?: string) =>
  apiFetch(baseUrl, `${evalPath(name)}/rescore/preview`, rescoreInit(since)).then(response => okJSON<EvalRescorePlan>(response))

export const runEvalRescore = (baseUrl: string, name: string, since?: string) =>
  apiFetch(baseUrl, `${evalPath(name)}/rescore`, rescoreInit(since)).then(response => okJSON<EvalRescoreResult>(response))

// EvalRun is what Run eval made (LEG-927): the cells of a pure eval, each
// a pending trial, in the order they start.
export interface EvalRun {
  eval: string
  due_at: string
  cells: EvalTrial[]
}

export const runEval = (baseUrl: string, name: string) =>
  apiFetch(baseUrl, `${evalPath(name)}/run`, { method: "POST" }).then(response => okJSON<EvalRun>(response))

// EvalCancelResult is what a cancel did: trials skipped before they
// started, running trials whose run was cancelled, and named trials that
// had already ended, left as they were.
export interface EvalCancelResult {
  eval: string
  skipped: EvalTrial[]
  cancelled: EvalTrial[]
  left?: EvalTrial[]
}

// cancelEvalTrials cancels an eval's trials: those named, or every pending
// and running one.
export const cancelEvalTrials = (baseUrl: string, name: string, trials?: string[]) => postTrials<EvalCancelResult>(baseUrl, name, "cancel", trials)

// postTrials posts a trial action of an eval: on those named, or on every
// trial it applies to.
const postTrials = <R,>(baseUrl: string, name: string, action: string, trials?: string[]) =>
  apiFetch(baseUrl, `${evalPath(name)}/${action}`, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(trials ? { trials } : {}) })
    .then(response => okJSON<R>(response))

// cancelSummary says what cancelling one trial did.
export function cancelSummary(id: string, result: EvalCancelResult): string {
  if (result.skipped.some(t => t.id === id)) return `Cancelled trial ${id}: it will not start.`
  if (result.cancelled.some(t => t.id === id)) return `Cancelled trial ${id}: its run is cancelled and the trial is unscored.`
  return `Trial ${id} had already ended, so nothing changed.`
}

// A trial runs while its run has not ended.
const runEnded = new Set(["succeeded", "failed", "cancelled", "stopped"])

// trialCancellable says whether Cancel applies to a trial: it is pending,
// or its run has not ended.
export const trialCancellable = (trial: EvalTrial) =>
  trial.status === "pending" && !trial.run_id ||
  (trial.status === "applied" || trial.status === "mixed") && !!trial.run_id && !!trial.run_status && !runEnded.has(trial.run_status)

// EvalReleaseResult is what a release did: trials a budget held, queued
// again over budget, and named trials that had already started.
export interface EvalReleaseResult {
  eval: string
  released: EvalTrial[]
  left?: EvalTrial[]
}

// releaseEvalTrials releases an eval's trials its budget holds: those
// named, or every one.
export const releaseEvalTrials = (baseUrl: string, name: string, trials?: string[]) => postTrials<EvalReleaseResult>(baseUrl, name, "release", trials)

// releaseSummary says what releasing one trial did.
export function releaseSummary(id: string, result: EvalReleaseResult): string {
  if (result.released.some(t => t.id === id)) return `Released trial ${id}: it starts when its turn comes, whatever the eval's own budget says.`
  return `Trial ${id} had already started, so nothing changed.`
}

// trialReleasable says whether Release applies to a trial: a pure trial,
// pending with no run, that a budget's caps hold (reason budget). A meter's
// hold is not lifted by Release, so it is not offered there.
export const trialReleasable = (trial: EvalTrial) =>
  trial.mode === "pure" && trial.status === "pending" && !trial.run_id && (trial.reason ?? "").split(":")[0].trim() === "budget"

// pureCells is how many cells a run of a pure eval makes: each case ×
// variant × repeat.
export const pureCells = (detail: EvalDetail) =>
  (detail.cases ?? 0) * Math.max(detail.variants?.length ?? 0, 1) * Math.max(detail.definition?.repeats ?? 0, 1)
