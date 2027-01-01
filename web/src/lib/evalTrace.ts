import { apiFetch } from "./api"
import { okJSON } from "./responseBody"

// A run's trace (LEG-909, GET /api/workflow-runs/{run_id}/trace): what each
// step attempt did and cost, each signal with its coverage. A signal's value
// is null unless its coverage is captured or partial, so what is not known is
// never shown as 0 (LEG-910). The shapes are internal/service/eval_trace.go's.

export type CoverageState = "captured" | "partial" | "not_captured" | "pruned" | "not_applicable"
export type Coverage = { state: CoverageState; reason?: string }
export type Signal<T> = { value: T | null; coverage: Coverage }

export type TraceModelUsage = { model: string; input: number; output: number; cache_read: number; cache_write: number; total: number; requests: number; cost_usd: number | null }
export type TraceTokens = { input: number; output: number; cache_read: number; cache_write: number; total: number; requests: number; models: TraceModelUsage[] | null }
export type TraceToolCalls = { total: number; errors: number; by_name: Record<string, number> | null }

export type TraceSums = {
  wall_ms: Signal<number>
  working_ms: Signal<number>
  waiting_ms: Signal<number>
  error_ms: Signal<number>
  tokens: Signal<TraceTokens>
  cost_usd: Signal<number>
  tool_calls: Signal<TraceToolCalls>
  heals: Signal<number>
  nudges: Signal<number>
  stalls: Signal<number>
  hook_blocks: Signal<number>
  permission_prompts: Signal<number>
  broker_refusals: Signal<number>
  plans: Signal<number>
}

type ContextSize = { tokens: number; source: "estimate" | "provider" } | null
export type SessionTrace = {
  requested_window: number | null
  observed_window: number
  capacity: number
  reserve: number
  turns: number
  reopens: number
  verified: boolean | null
  first_verified_ms: number | null
  compactions: { duration_ms: number; before: ContextSize; after: ContextSize; next_input: ContextSize }[]
}

export type AttemptTrace = TraceSums & {
  session?: SessionTrace | null
  id: string
  number: number
  status: string
  started_at: string
  ended_at?: string
  execution_id?: string
  child_runs?: string[] | null
  agent_tool: Signal<string>
  tool_version: Signal<string>
  tier: Signal<string>
  models: Signal<string[]>
}

export type StepTrace = { path: string; step_id: string; title?: string; executor_type: string; status: string; retries: Signal<number>; total: TraceSums; attempts: AttemptTrace[] | null }
export type RunTrace = { run_id: string; workflow: string; digest: string; status: string; trial_mode?: string; card_id?: string; steps: StepTrace[] | null }

export const fetchRunTrace = (baseUrl: string, runId: string) =>
  apiFetch(baseUrl, `/api/workflow-runs/${encodeURIComponent(runId)}/trace`).then(response => okJSON<RunTrace>(response))

// Why a signal is partial, not captured or not applicable, in words. A reason
// this list does not know is shown as the server names it.
const reasonWords: Record<string, string> = {
  // partial
  rollup: "daily sums only, past the event retention",
  card_level: "counted for the whole card",
  unpriced: "some requests have no price",
  some_attempts: "some attempts are not known",
  ring_overflow: "some calls were dropped",
  // not captured
  no_activity: "the agent reported no activity",
  before_activity_epoch: "the agent started before activity was recorded",
  no_usage_source: "nothing reported this agent's usage",
  no_capture_record: "tool calls were not recorded for this agent",
  no_capability: "this agent tool does not report its tool calls",
  not_attached: "tool-call capture was not attached",
  stream_not_followed: "no live stream of this agent was followed",
  no_report: "its managed hooks reported no runs",
  not_recorded: "not recorded for this agent",
  no_work_item: "the card's work was not followed",
  no_execution: "the agent's execution is not kept",
  // not applicable
  no_agent: "this step ran no agent",
  no_managed_hooks: "the agent was given no managed hooks",
}

const stateWords: Record<CoverageState, string> = { captured: "Captured", partial: "Partial", not_captured: "Not captured", pruned: "Pruned", not_applicable: "Not applicable" }

// coverageText says what a signal's coverage means, "" when it is captured.
export function coverageText(coverage: Coverage): string {
  if (coverage.state === "captured") return ""
  const state = stateWords[coverage.state] ?? coverage.state.replaceAll("_", " ")
  if (coverage.state === "pruned" && !coverage.reason) return `${state}: gone with its retention`
  if (!coverage.reason) return state
  return `${state}: ${reasonWords[coverage.reason] ?? coverage.reason.replaceAll("_", " ")}`
}

// durationText is a time in milliseconds: 450ms, 12s, 2m 05s, 1h 02m.
export function durationText(ms: number): string {
  if (ms > 0 && ms < 1000) return `${ms}ms`
  const seconds = Math.round(ms / 1000)
  if (seconds < 60) return `${seconds}s`
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return `${minutes}m ${String(seconds % 60).padStart(2, "0")}s`
  return `${Math.floor(minutes / 60)}h ${String(minutes % 60).padStart(2, "0")}m`
}

export const countText = (n: number) => n.toLocaleString("en-US")
export const costText = (usd: number) => `$${usd.toFixed(2)}`
