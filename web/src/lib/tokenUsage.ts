import { apiFetch } from "./api"

// Token usage (LEG-734): GET /api/report/usage, what agents' model requests
// used, cut by what Legato knows they were for. See docs/ai/token-usage.md.

export const usageGroups = ["workflow", "run", "step", "task", "agent", "role", "model", "repo", "subscription", "account", "day", "execution"] as const
export type UsageGroup = typeof usageGroups[number] | "loop"

export const usageGroupLabels: Record<UsageGroup, string> = {
  workflow: "Workflow", run: "Run", step: "Step", task: "Task", agent: "Agent", role: "Role", model: "Model", repo: "Repository",
  subscription: "Subscription", account: "Account", day: "Day", execution: "Execution", loop: "Review loop",
}

export interface UsageTotals {
  requests: number
  tokens: number
  input_tokens: number
  output_tokens: number
  cache_read_tokens: number
  cache_write_tokens: number
  estimated_requests: number
  subagent_tokens: number
  compaction_tokens: number
  cache_hit_ratio: number | null
  // Absent in the report of an older Legato.
  subscriptions?: UsageSubscription[]
  // Only when the report was asked for it, and only where every request has
  // a price.
  api_equivalent_usd?: number
}

// A subscription that served requests, and what they used of its windows, in
// points: over several windows they add up past 100. No windows without a
// meter, or before the meter rose for them.
export interface UsageSubscription {
  id: string
  name: string
  requests: number
  tokens: number
  windows: { meter: string; label: string; percent: number }[]
}

export interface UsageSpread { runs: number; median_tokens: number; p90_tokens: number }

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
    tokens_per_merged_pr: number | null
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

export function formatPercent(n: number): string {
  if (n < 0.1) return "<0.1%"
  return `${n < 10 ? n.toFixed(1) : Math.round(n).toLocaleString()}%`
}

// shareText is a share of one window: "3.1% of Claude · Work weekly".
export function shareText(subscription: UsageSubscription, window: UsageSubscription["windows"][number]): string {
  return `${formatPercent(window.percent)} of ${subscription.name} ${window.label}`
}

export function shareTexts({ subscriptions = [] }: Pick<UsageTotals, "subscriptions">): string[] {
  return subscriptions.flatMap(subscription => subscription.windows.map(window => shareText(subscription, window)))
}

// usageWords is a usage in one line: its tokens, and its shares.
export function usageWords(totals: Pick<UsageTotals, "tokens" | "subscriptions">): string {
  return [`${formatTokens(totals.tokens)} tokens`, ...shareTexts(totals)].join(" · ")
}

export function ratioText(ratio: number | null): string {
  return ratio === null ? "—" : `${Math.round(ratio * 100)}%`
}

// Where a row leads: the group that breaks it down.
export const usageDrill: Partial<Record<UsageGroup, UsageGroup>> = {
  workflow: "run", run: "step", step: "execution", task: "step", agent: "execution", role: "task", model: "workflow",
  repo: "workflow", subscription: "workflow", account: "workflow", day: "workflow", loop: "execution",
}

export function usageLink(filters: Partial<Record<UsageGroup, string>>, group: UsageGroup): string {
  return `/reports/usage?${new URLSearchParams({ ...filters, group, range: "all" })}`
}
