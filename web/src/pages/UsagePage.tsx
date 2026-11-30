import { useEffect, useState } from "react"
import { Link, useSearchParams } from "react-router-dom"
import { ChevronRight, X } from "lucide-react"
import { ReportTabs } from "../components/ReportTabs"
import { Button } from "../components/ui/Button"
import { LoadingState } from "../components/ui/LoadingState"
import { useServer } from "../hooks/useServer"
import {
  costText, fetchUsageReport, formatTokens, formatUsd, ratioText, usageDrill, usageGroupLabels, usageGroups,
  type UsageGroup, type UsageReport, type UsageRow, type UsageTotals,
} from "../lib/tokenUsage"
import { cn } from "../lib/utils"

// The Usage page (LEG-734): what agents' model requests used, cut and
// drilled into. The address holds the whole view (range, group, filters),
// so a view can be linked to and Back goes up a level. See docs/ai/web-ui.md.

const ranges = [
  { value: "1", label: "Today" }, { value: "7", label: "7 days" }, { value: "30", label: "30 days" }, { value: "90", label: "90 days" }, { value: "all", label: "All" },
]

const filterGroups: UsageGroup[] = [...usageGroups, "loop"]

function localDay(daysAgo: number): string {
  const day = new Date()
  day.setDate(day.getDate() - daysAgo)
  return `${day.getFullYear()}-${String(day.getMonth() + 1).padStart(2, "0")}-${String(day.getDate()).padStart(2, "0")}`
}

// apiQuery is the view as the API takes it.
function apiQuery(params: URLSearchParams): Record<string, string> {
  const range = params.get("range") || "7"
  const query: Record<string, string> = { group_by: params.get("group") || "workflow", from: range === "all" ? "2000-01-01" : localDay(Number(range) - 1) }
  if (params.get("nested") === "own") query.nested = "own"
  for (const group of filterGroups) {
    const value = params.get(group)
    if (value) query[group] = value
  }
  return query
}

export function UsagePage() {
  const { baseUrl } = useServer()
  const [params, setParams] = useSearchParams()
  const [report, setReport] = useState<UsageReport | null>(null)
  const [error, setError] = useState("")
  const [loading, setLoading] = useState(true)
  const [reload, setReload] = useState(0)
  const query = JSON.stringify(apiQuery(params))
  const group = (params.get("group") || "workflow") as UsageGroup
  const range = params.get("range") || "7"

  useEffect(() => {
    const controller = new AbortController()
    setLoading(true)
    setError("")
    fetchUsageReport(baseUrl, JSON.parse(query) as Record<string, string>, controller.signal).then(got => {
      if (!controller.signal.aborted) setReport(got)
    }).catch(cause => {
      if (!controller.signal.aborted) setError(cause instanceof Error ? cause.message : String(cause))
    }).finally(() => {
      if (!controller.signal.aborted) setLoading(false)
    })
    return () => controller.abort()
  }, [baseUrl, query, reload])

  function change(values: Record<string, string | null>) {
    const next = new URLSearchParams(params)
    for (const [key, value] of Object.entries(values)) {
      if (value === null) next.delete(key)
      else next.set(key, value)
    }
    setParams(next)
  }

  // A row opens its breakdown: the row as a filter, its drill as the group.
  function open(row: UsageRow) {
    const next = usageDrill[group]
    if (!next) return
    change({ [group]: row.key || "none", group: next, ...names(row) })
  }

  // What a filter's chip says, kept in the address: an ID says nothing.
  function names(row: UsageRow): Record<string, string> {
    return row.label && row.label !== row.key ? { [`${group}_name`]: row.label } : {}
  }

  const filters = filterGroups.filter(name => params.get(name))
  return <main className="flex min-h-0 flex-1 flex-col overflow-y-auto px-4 py-4 font-lw text-lw-text sm:px-6 md:py-6" aria-busy={loading}>
    <div className="mx-auto w-full min-w-0 max-w-6xl">
      <h1 className="text-xl font-semibold">Time &amp; usage</h1>
      <div className="mt-2"><ReportTabs /></div>
      <div role="group" aria-label="Range" className="mt-4 flex flex-wrap gap-2">
        {ranges.map(item => <Pill key={item.value} pressed={range === item.value} onClick={() => change({ range: item.value })}>{item.label}</Pill>)}
      </div>
      {error && <div role="alert" className="mt-4 flex flex-wrap items-center gap-3 text-sm text-lw-error">{error}<Button variant="outline" size="sm" onClick={() => setReload(n => n + 1)}>Retry</Button></div>}
      {!report && loading && <LoadingState label="Loading usage…" size="inline" className="mt-6" />}
      {report && <Headline report={report} top={filters.length === 0} />}
      {filters.length > 0 && <ul aria-label="Filters" className="mt-5 flex flex-wrap gap-2">
        {filters.map(name => {
          const value = params.get(`${name}_name`) || params.get(name) || ""
          return <li key={name}>
            <button type="button" aria-label={`Remove ${usageGroupLabels[name]} ${value}`} onClick={() => change({ [name]: null, [`${name}_name`]: null })}
              className="inline-flex min-h-9 max-w-full items-center gap-1.5 rounded-full border border-lw-accent bg-lw-selected px-3 text-[13px]">
              <span className="text-lw-text-2">{usageGroupLabels[name]}</span><span className="min-w-0 break-all">{value}</span><X size={13} aria-hidden="true" className="shrink-0" />
            </button>
          </li>
        })}
      </ul>}
      <div className="mt-5 flex flex-wrap items-center gap-2">
        <div role="group" aria-label="Group by" className="flex min-w-0 flex-wrap gap-2">
          {usageGroups.map(name => <Pill key={name} pressed={group === name} onClick={() => change({ group: name })}>{usageGroupLabels[name]}</Pill>)}
        </div>
      </div>
      {(group === "step" || group === "workflow" || group === "run") && <label className="mt-3 flex min-h-9 items-center gap-2 text-[13px] text-lw-text-2">
        <input type="checkbox" checked={params.get("nested") === "own"} onChange={event => change({ nested: event.target.checked ? "own" : null })} />
        Show called workflows on their own
      </label>}
      {report && report.group_by === group && (report.rows.length === 0
        ? !loading && <p className="mt-6 text-sm text-lw-text-2">No usage in this range.</p>
        : <UsageTable report={report} group={group} onOpen={usageDrill[group] ? open : undefined} />)}
    </div>
  </main>
}

function Pill({ pressed, onClick, children }: { pressed: boolean; onClick: () => void; children: React.ReactNode }) {
  return <button type="button" aria-pressed={pressed} onClick={onClick}
    className={cn("inline-flex min-h-9 items-center rounded-full border px-3 text-[13px]", pressed ? "border-lw-accent bg-lw-selected text-lw-text" : "border-lw-line-strong bg-lw-surface text-lw-text-2 hover:text-lw-text")}>
    {children}
  </button>
}

function Tile({ label, value, detail }: { label: string; value: string; detail?: string }) {
  return <div className="min-w-0 rounded-lg border border-lw-line bg-lw-surface p-3">
    <dt className="text-xs text-lw-text-2">{label}</dt>
    <dd className="m-0 mt-1 text-xl font-semibold tabular-nums">{value}</dd>
    {detail && <dd className="m-0 mt-0.5 text-xs text-lw-faint">{detail}</dd>}
  </div>
}

function Headline({ report, top }: { report: UsageReport; top: boolean }) {
  const { totals, headline } = report
  if (totals.requests === 0) return null
  const spread = headline.run_spread
  const notes = [
    totals.unpriced_requests > 0 && `${totals.unpriced_requests.toLocaleString()} requests of models with no price are not in the cost: add their prices to usage.prices.`,
    totals.estimated_requests > 0 && `${totals.estimated_requests.toLocaleString()} compactions are estimated from the context's size.`,
  ].filter(Boolean)
  return <section aria-label="Totals" className="mt-4">
    <dl className="m-0 grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-5">
      <Tile label="Estimated cost" value={costText(totals)} detail={`${totals.requests.toLocaleString()} requests`} />
      <Tile label="Tokens" value={formatTokens(totals.tokens)} detail={`${formatTokens(totals.output_tokens)} output`} />
      <Tile label="Cache hits" value={ratioText(totals.cache_hit_ratio)} detail="of input" />
      <Tile label="Per merged PR" value={headline.cost_per_merged_pr === null ? "—" : formatUsd(headline.cost_per_merged_pr)} detail={`${headline.merged_prs} merged`} />
      <Tile label="Per workflow run" value={spread.runs === 0 ? "—" : formatUsd(spread.median_usd)} detail={spread.runs === 0 ? "No runs" : `median of ${spread.runs} · p90 ${formatUsd(spread.p90_usd)}`} />
    </dl>
    <Split headline={headline} />
    {top && <div className="mt-3 grid gap-3 sm:grid-cols-2">
      <Top title="Top runs" rows={headline.top_runs} link={row => row.run_id ? `/workflows/runs/${encodeURIComponent(row.run_id)}` : ""} />
      <Top title="Top tasks" rows={headline.top_tasks} link={row => row.task_id ? `/board?highlight_task=${encodeURIComponent(row.task_id)}` : ""} />
    </div>}
    {notes.map(note => <p key={String(note)} className="mt-2 text-xs text-lw-text-2">{note}</p>)}
  </section>
}

// Split is what went on building, reviewing and the rest, by cost, or by
// tokens where nothing has a price.
function Split({ headline }: { headline: UsageReport["headline"] }) {
  const byCost = headline.build.cost_usd + headline.review.cost_usd + headline.other.cost_usd > 0
  const size = (totals: UsageTotals) => byCost ? totals.cost_usd : totals.tokens
  const parts = [
    { label: "Build", totals: headline.build, color: "bg-lw-accent" },
    { label: "Review", totals: headline.review, color: "bg-lw-done" },
    { label: "Other", totals: headline.other, color: "bg-lw-faint" },
  ]
  const total = parts.reduce((sum, part) => sum + size(part.totals), 0)
  if (total === 0) return null
  return <div className="mt-3 rounded-lg border border-lw-line bg-lw-surface p-3">
    <div aria-hidden="true" className="flex h-2 gap-0.5 overflow-hidden rounded-full">
      {parts.map(part => size(part.totals) > 0 && <span key={part.label} className={part.color} style={{ width: `${size(part.totals) / total * 100}%` }} />)}
    </div>
    <ul aria-label="Build and review" className="mt-2 flex flex-wrap gap-x-5 gap-y-1 text-xs text-lw-text-2">
      {parts.map(part => <li key={part.label} className="flex items-center gap-1.5">
        <i aria-hidden="true" className={cn("size-2 rounded-sm", part.color)} />{part.label}
        <span className="font-lw-mono text-lw-text">{part.totals.requests === 0 ? formatUsd(0) : costText(part.totals)}</span>
        <span>{Math.round(size(part.totals) / total * 100)}%</span>
      </li>)}
    </ul>
  </div>
}

function Top({ title, rows, link }: { title: string; rows: UsageRow[]; link: (row: UsageRow) => string }) {
  if (rows.length === 0) return null
  return <section className="min-w-0 rounded-lg border border-lw-line bg-lw-surface p-3">
    <h2 className="text-xs text-lw-text-2">{title}</h2>
    <ol className="mt-1.5 space-y-1 text-[13px]">
      {rows.map(row => <li key={row.key} className="flex items-baseline justify-between gap-3">
        <Link to={link(row)} className="min-w-0 truncate text-lw-link underline-offset-2 hover:underline" title={row.detail}>{row.label}{row.detail && <span className="text-lw-text-2"> {row.detail}</span>}</Link>
        <span className="shrink-0 font-lw-mono text-xs">{costText(row)}</span>
      </li>)}
    </ol>
  </section>
}

const th = "px-2 py-2 text-right text-xs font-medium text-lw-text-2 first:pl-3 first:text-left last:pr-3"
const td = "px-2 py-2 text-right align-top font-lw-mono text-xs tabular-nums last:pr-3"

function UsageTable({ report, group, onOpen }: { report: UsageReport; group: UsageGroup; onOpen?: (row: UsageRow) => void }) {
  const byCost = report.totals.cost_usd > 0
  const most = Math.max(1e-9, ...report.rows.map(row => byCost ? row.cost_usd : row.tokens))
  return <div className="mt-3 overflow-hidden rounded-lg border border-lw-line bg-lw-surface">
    <table aria-label={`Usage by ${usageGroupLabels[group].toLowerCase()}`} className="w-full table-fixed">
      <colgroup><col /><col className="hidden w-24 sm:table-column" /><col className="hidden w-20 sm:table-column" /><col className="w-[4.5rem] sm:w-24" /><col className="w-20 sm:w-24" /></colgroup>
      <thead><tr>
        <th className={th}>{usageGroupLabels[group]}</th><th className={cn(th, "hidden sm:table-cell")}>Requests</th><th className={cn(th, "hidden sm:table-cell")}>Cache hits</th><th className={th}>Tokens</th><th className={th}>Cost</th>
      </tr></thead>
      <tbody>{report.rows.map(row => <UsageRows key={row.key} row={row} share={(byCost ? row.cost_usd : row.tokens) / most} group={group} onOpen={onOpen} />)}</tbody>
    </table>
  </div>
}

function UsageRows({ row, share, group, onOpen }: { row: UsageRow; share: number; group: UsageGroup; onOpen?: (row: UsageRow) => void }) {
  const run = group === "run" && row.run_id ? row.run_id : ""
  const name = <>
    <span className="min-w-0 break-words">{row.label}</span>
    {row.detail && <span className="mt-0.5 line-clamp-2 block text-xs text-lw-text-2">{row.detail}</span>}
  </>
  return <>
    <tr className="border-t border-lw-line">
      <td className="min-w-0 py-2 pl-3 pr-2 align-top text-[13px]">
        {onOpen
          ? <button type="button" onClick={() => onOpen(row)} className="flex w-full min-w-0 items-start gap-1 text-left hover:text-lw-link"><span className="min-w-0 flex-1">{name}</span><ChevronRight size={14} aria-hidden="true" className="mt-0.5 shrink-0 text-lw-faint" /></button>
          : <div>{name}</div>}
        <div aria-hidden="true" className="mt-1.5 h-1 rounded-full bg-lw-idle-soft"><div className="h-1 rounded-full bg-lw-accent" style={{ width: `${Math.max(share * 100, share > 0 ? 1 : 0)}%` }} /></div>
        {(run || (row.run_spread && row.run_spread.runs > 1)) && <p className="mt-1 text-xs text-lw-faint">
          {run && <Link to={`/workflows/runs/${encodeURIComponent(run)}`} className="text-lw-link underline-offset-2 hover:underline">Open run</Link>}
          {row.run_spread && row.run_spread.runs > 1 && `${row.run_spread.runs} runs · median ${formatUsd(row.run_spread.median_usd)} · p90 ${formatUsd(row.run_spread.p90_usd)}`}
        </p>}
      </td>
      <td className={cn(td, "hidden sm:table-cell")}>{row.requests.toLocaleString()}</td>
      <td className={cn(td, "hidden sm:table-cell")}>{ratioText(row.cache_hit_ratio)}</td>
      <td className={td}>{formatTokens(row.tokens)}</td>
      <td className={td}>{costText(row)}</td>
    </tr>
    {row.versions?.map(version => <tr key={version.digest} className="text-lw-text-2">
      <td className="py-1 pl-6 pr-2 text-xs" title={version.digest}>{version.label}</td>
      <td className={cn(td, "hidden py-1 sm:table-cell")}>{version.requests.toLocaleString()}</td>
      <td className={cn(td, "hidden py-1 sm:table-cell")}>{ratioText(version.cache_hit_ratio)}</td>
      <td className={cn(td, "py-1")}>{formatTokens(version.tokens)}</td>
      <td className={cn(td, "py-1")}>{costText(version)}</td>
    </tr>)}
  </>
}
