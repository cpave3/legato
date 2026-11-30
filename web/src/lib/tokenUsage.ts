import { apiFetch } from "./api"

// Token usage (LEG-734): GET /api/report/usage, what agents' model requests
// used, cut by what Legato knows they were for. See docs/ai/token-usage.md.

export const usageGroups = ["workflow", "run", "step", "task", "agent", "role", "model", "repo", "account", "day", "execution"] as const
export type UsageGroup = typeof usageGroups[number] | "loop"

export const usageGroupLabels: Record<UsageGroup, string> = {
  workflow: "Workflow", run: "Run", step: "Step", task: "Task", agent: "Agent", role: "Role", model: "Model", repo: "Repository",
  account: "Account", day: "Day", execution: "Execution", loop: "Review loop",
}

export interface UsageTotals {
  requests: number
  tokens: number
  input_tokens: number
  output_tokens: number
  cache_read_tokens: number
  cache_write_tokens: number
  cost_usd: number
  unpriced_requests: number
  estimated_requests: number
  subagent_tokens: number
  compaction_tokens: number
  cache_hit_ratio: number | null
}

export interface UsageSpread { runs: number; median_tokens: number; p90_tokens: number; median_usd: number; p90_usd: number }

export interface UsageVersion extends UsageTotals { digest: string; label: string }

export interface UsageRow extends UsageTotals {
  key: string
  label: string
  detail?: string
  run_spread?: UsageSpread
  versions?: UsageVersion[]
  task_id?: string
  run_id?: string
  loop_id?: string
  pass?: number
  workflow?: string
  step?: string
  role?: string
  tool?: string
}

export interface UsageReport {
  from: string
  to: string
  group_by: string
  nested: "rollup" | "own"
  totals: UsageTotals
  headline: {
    merged_prs: number
    cost_per_merged_pr: number | null
    run_spread: UsageSpread
    top_runs: UsageRow[]
    top_tasks: UsageRow[]
    review: UsageTotals
    build: UsageTotals
    other: UsageTotals
  }
  rows: UsageRow[]
}

export async function fetchUsageReport(baseUrl: string, query: Record<string, string>, signal?: AbortSignal): Promise<UsageReport> {
  const response = await apiFetch(baseUrl, `/api/report/usage?${new URLSearchParams(query)}`, { signal })
  if (!response.ok) {
    const body = await response.json().catch(() => null) as { error?: string } | null
    throw new Error(body?.error || `Request failed (${response.status})`)
  }
  const report = await response.json() as UsageReport
  if (!report?.totals || !Array.isArray(report.rows)) throw new Error("The usage report could not be read")
  return report
}

export function formatTokens(n: number): string {
  if (n >= 1e9) return `${(n / 1e9).toFixed(1)}B`
  if (n >= 1e6) return `${(n / 1e6).toFixed(1)}M`
  if (n >= 1e3) return `${(n / 1e3).toFixed(1)}k`
  return String(n)
}

export function formatUsd(n: number): string {
  if (n > 0 && n < 0.01) return "<$0.01"
  return new Intl.NumberFormat("en-US", { style: "currency", currency: "USD" }).format(n)
}

// costText is a cost as far as it is known: a + marks requests of models
// with no price, left out of it.
export function costText(totals: Pick<UsageTotals, "cost_usd" | "requests" | "unpriced_requests">): string {
  if (totals.requests > 0 && totals.unpriced_requests === totals.requests) return "No price"
  return formatUsd(totals.cost_usd) + (totals.unpriced_requests > 0 ? "+" : "")
}

export function usageWords(totals: Pick<UsageTotals, "tokens" | "cost_usd" | "requests" | "unpriced_requests">): string {
  return `${formatTokens(totals.tokens)} tokens · ${costText(totals)}`
}

export function ratioText(ratio: number | null): string {
  return ratio === null ? "—" : `${Math.round(ratio * 100)}%`
}

// Where a row leads: the group that breaks it down.
export const usageDrill: Partial<Record<UsageGroup, UsageGroup>> = {
  workflow: "run", run: "step", step: "execution", task: "step", agent: "execution", role: "task", model: "workflow",
  repo: "workflow", account: "workflow", day: "workflow", loop: "execution",
}

export function usageLink(filters: Partial<Record<UsageGroup, string>>, group: UsageGroup): string {
  return `/reports/usage?${new URLSearchParams({ ...filters, group, range: "all" })}`
}
