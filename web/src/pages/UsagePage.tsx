import { useEffect, useState } from "react"
import { PageFrame } from "../components/shell/PageFrame"
import { Link, useSearchParams } from "react-router-dom"
import { BarChart3, ChevronRight, X } from "lucide-react"
import { ReportTabs } from "../components/ReportTabs"
import { PageHeader } from "../components/shell/PageHeader"
import { Button } from "../components/ui/Button"
import { EmptyState } from "../components/ui/EmptyState"
import { InlineNotice } from "../components/ui/InlineNotice"
import { LoadingState } from "../components/ui/LoadingState"
import { SectionLabel } from "../components/ui/SectionLabel"
import { useServer } from "../hooks/useServer"
import {
  fetchUsageReport, formatPercent, formatTokens, formatUsd, ratioText, shareTexts, usageDrill, usageGroupLabels, usageGroups,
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
  if (params.get("api") === "1") query.api_equivalent = "true"
  for (const group of filterGroups) {
    const value = params.get(group)
    if (value) query[group] = value
  }
  return query
}

type Change = (values: Record<string, string | null>) => void

// useView is the view the address holds, and how to change it.
function useView() {
  const [params, setParams] = useSearchParams()
  const change: Change = values => {
    const next = new URLSearchParams(params)
    for (const [key, value] of Object.entries(values)) {
      if (value === null) next.delete(key)
      else next.set(key, value)
    }
    setParams(next)
  }
  return {
    params, change, query: JSON.stringify(apiQuery(params)),
    group: (params.get("group") || "workflow") as UsageGroup,
    filters: filterGroups.filter(name => params.get(name)),
  }
}

// useReport reads the view's report; the last one stays while another loads.
function useReport(query: string) {
  const { baseUrl } = useServer()
  const [report, setReport] = useState<UsageReport | null>(null)
  const [error, setError] = useState("")
  const [loading, setLoading] = useState(true)
  const [attempt, setAttempt] = useState(0)
  useEffect(() => {
    const controller = new AbortController()
    const live = (act: () => void) => { if (!controller.signal.aborted) act() }
    setLoading(true)
    setError("")
    fetchUsageReport(baseUrl, JSON.parse(query) as Record<string, string>, controller.signal)
      .then(got => live(() => setReport(got)))
      .catch(cause => live(() => setError(cause instanceof Error ? cause.message : String(cause))))
      .finally(() => live(() => setLoading(false)))
    return () => controller.abort()
  }, [baseUrl, query, attempt])
  return { report, error, loading, retry: () => setAttempt(n => n + 1) }
}

export function UsagePage() {
  const { params, change, query, group, filters } = useView()
  const { report, error, loading, retry } = useReport(query)
  return <PageFrame width="wide" header={<PageHeader title="Reports" tabs={<ReportTabs />} />}>
    <div aria-busy={loading}>
      <Ranges range={params.get("range") || "7"} change={change} />
      {error && <div className="mt-4 flex flex-wrap items-center gap-3">
        <InlineNotice variant="error" className="min-w-0 flex-1">Could not load usage: {error}</InlineNotice>
        <Button variant="outline" size="sm" onClick={retry}>Retry</Button>
      </div>}
      {!report && loading && <LoadingState label="Loading usage…" size="inline" className="mt-6" />}
      {report && <Headline report={report} top={filters.length === 0} />}
      <Filters params={params} filters={filters} change={change} />
      <Groups params={params} group={group} change={change} />
      {report?.group_by === group && <Results report={report} group={group} priced={params.get("api") === "1"} change={change} loading={loading} />}
    </div>
  </PageFrame>
}

function Ranges({ range, change }: { range: string; change: Change }) {
  return <div role="group" aria-label="Range" className="flex flex-wrap gap-2">
    {ranges.map(item => <Pill key={item.value} pressed={range === item.value} onClick={() => change({ range: item.value })}>{item.label}</Pill>)}
  </div>
}

function Filters({ params, filters, change }: { params: URLSearchParams; filters: UsageGroup[]; change: Change }) {
  if (filters.length === 0) return null
  return <ul aria-label="Filters" className="mt-5 flex flex-wrap gap-2">
    {filters.map(name => {
      const value = params.get(`${name}_name`) || params.get(name) || ""
      return <li key={name}>
        <button type="button" aria-label={`Remove ${usageGroupLabels[name]} ${value}`} onClick={() => change({ [name]: null, [`${name}_name`]: null })}
          className="inline-flex min-h-9 max-w-full items-center gap-1.5 rounded-full border border-lw-accent bg-lw-selected px-3 text-body-dense">
          <span className="text-lw-text-2">{usageGroupLabels[name]}</span><span className="min-w-0 break-all">{value}</span><X size={13} aria-hidden="true" className="shrink-0" />
        </button>
      </li>
    })}
  </ul>
}

// The groups whose rows can be a called workflow's own.
const nestedGroups: UsageGroup[] = ["step", "workflow", "run"]

function Groups({ params, group, change }: { params: URLSearchParams; group: UsageGroup; change: Change }) {
  return <>
    <div role="group" aria-label="Group by" className="mt-5 flex min-w-0 flex-wrap gap-2">
      {usageGroups.map(name => <Pill key={name} pressed={group === name} onClick={() => change({ group: name })}>{usageGroupLabels[name]}</Pill>)}
    </div>
    <div className="mt-3 flex flex-wrap gap-x-5">
      {nestedGroups.includes(group) && <Toggle label="Show called workflows on their own" checked={params.get("nested") === "own"} onChange={on => change({ nested: on ? "own" : null })} />}
      <Toggle label="Show API-equivalent cost" checked={params.get("api") === "1"} onChange={on => change({ api: on ? "1" : null })} />
    </div>
  </>
}

function Toggle({ label, checked, onChange }: { label: string; checked: boolean; onChange: (on: boolean) => void }) {
  return <label className="flex min-h-9 items-center gap-2 text-body-dense text-lw-text-2">
    <input type="checkbox" checked={checked} onChange={event => onChange(event.target.checked)} />
    {label}
  </label>
}

// Results is the table, its rows opening their breakdown: the row as a
// filter, its drill as the group. A row's name goes with it, for the
// filter's chip: an ID says nothing.
function Results({ report, group, priced, change, loading }: { report: UsageReport; group: UsageGroup; priced: boolean; change: Change; loading: boolean }) {
  if (report.rows.length === 0) return loading ? null : <EmptyState icon={BarChart3} title="No usage in this range" className="mt-3 rounded-lg border border-lw-line bg-lw-surface" />
  const next = usageDrill[group]
  const open = next && ((row: UsageRow) => change({
    [group]: row.key || "none", group: next, [`${group}_name`]: row.label !== row.key ? row.label : null,
  }))
  return <UsageTable report={report} group={group} priced={priced} onOpen={open} />
}

function Pill({ pressed, onClick, children }: { pressed: boolean; onClick: () => void; children: React.ReactNode }) {
  return <button type="button" aria-pressed={pressed} onClick={onClick}
    className={cn("inline-flex min-h-9 items-center rounded-full border px-3 text-body-dense", pressed ? "border-lw-accent bg-lw-selected text-lw-text" : "border-lw-line-strong bg-lw-surface text-lw-text-2 hover:text-lw-text")}>
    {children}
  </button>
}

function Tile({ label, value, detail }: { label: string; value: string; detail?: string }) {
  return <div className="min-w-0 rounded-lg border border-lw-line bg-lw-surface p-3">
    <dt className="text-xs text-lw-text-2">{label}</dt>
    <dd className="m-0 mt-1 text-xl font-semibold tabular-nums">{value}</dd>
    {detail && <dd className="m-0 mt-0.5 text-xs text-lw-text-2">{detail}</dd>}
  </div>
}

function Headline({ report, top }: { report: UsageReport; top: boolean }) {
  const { totals, headline } = report
  if (totals.requests === 0) return null
  const spread = headline.run_spread
  return <section aria-label="Totals" className="mt-4">
    <dl className="m-0 grid grid-cols-2 gap-2 sm:grid-cols-4">
      <Tile label="Tokens" value={formatTokens(totals.tokens)} detail={`${totals.requests.toLocaleString()} requests`} />
      <Tile label="Input" value={formatTokens(totals.input_tokens)} />
      <Tile label="Output" value={formatTokens(totals.output_tokens)} />
      <Tile label="Cache hits" value={ratioText(totals.cache_hit_ratio)} detail="of input" />
      <Tile label="Cache read" value={formatTokens(totals.cache_read_tokens)} />
      <Tile label="Cache write" value={formatTokens(totals.cache_write_tokens)} />
      <Tile label="Per merged PR" value={headline.tokens_per_merged_pr === null ? "—" : formatTokens(headline.tokens_per_merged_pr)} detail={`${headline.merged_prs} merged`} />
      <Tile label="Per workflow run" value={spread.runs === 0 ? "—" : formatTokens(spread.median_tokens)} detail={spread.runs === 0 ? "No runs" : `median of ${spread.runs}, p90 ${formatTokens(spread.p90_tokens)}`} />
    </dl>
    <Subscriptions totals={totals} />
    <Split headline={headline} />
    {top && <div className="mt-3 grid gap-3 sm:grid-cols-2">
      <Top title="Top runs" rows={headline.top_runs} link={row => row.run_id ? `/workflows/runs/${encodeURIComponent(row.run_id)}` : ""} />
      <Top title="Top tasks" rows={headline.top_tasks} link={row => row.task_id ? `/board?highlight_task=${encodeURIComponent(row.task_id)}` : ""} />
    </div>}
    {totals.estimated_requests > 0 && <p className="mt-2 text-xs text-lw-text-2">{totals.estimated_requests.toLocaleString()} compactions are estimated from the context's size.</p>}
  </section>
}

// Subscriptions are those that served the requests, each with what was used
// of its windows: one bar per window, over several windows more than full.
function Subscriptions({ totals }: { totals: UsageTotals }) {
  const subscriptions = totals.subscriptions ?? []
  if (subscriptions.length === 0) return null
  return <ul aria-label="Subscriptions" className="mt-3 divide-y divide-lw-line rounded-lg border border-lw-line bg-lw-surface px-3">
    {subscriptions.map(subscription => <li key={subscription.id} className="grid gap-x-5 gap-y-1.5 py-2.5 sm:grid-cols-[14rem_minmax(0,1fr)]">
      <div className="min-w-0 text-body-dense"><span className="block break-words">{subscription.name}</span><span className="block text-xs text-lw-text-2">{formatTokens(subscription.tokens)} tokens</span></div>
      {subscription.windows.length > 0 && <div className="grid min-w-0 gap-x-5 gap-y-1.5 sm:grid-cols-2">
        {subscription.windows.map(window => <div key={window.meter} className="min-w-0">
          <div aria-hidden="true" className="h-1.5 overflow-hidden rounded-full bg-lw-idle-soft"><div className="h-full rounded-full bg-lw-accent" style={{ width: `${Math.min(Math.max(window.percent, 1), 100)}%` }} /></div>
          <p className="mt-1 text-xs text-lw-text-2">{formatPercent(window.percent)} of a {window.label} window</p>
        </div>)}
      </div>}
    </li>)}
  </ul>
}

// Split is what went on building, reviewing and the rest, by tokens.
function Split({ headline }: { headline: UsageReport["headline"] }) {
  const parts = [
    { label: "Build", totals: headline.build, color: "bg-lw-accent" },
    { label: "Review", totals: headline.review, color: "bg-lw-done" },
    { label: "Other", totals: headline.other, color: "bg-lw-faint" },
  ]
  const total = parts.reduce((sum, part) => sum + part.totals.tokens, 0)
  if (total === 0) return null
  return <div className="mt-3 rounded-lg border border-lw-line bg-lw-surface p-3">
    <div aria-hidden="true" className="flex h-2 gap-0.5 overflow-hidden rounded-full">
      {parts.map(part => part.totals.tokens > 0 && <span key={part.label} className={part.color} style={{ width: `${part.totals.tokens / total * 100}%` }} />)}
    </div>
    <ul aria-label="Build and review" className="mt-2 flex flex-wrap gap-x-5 gap-y-1 text-xs text-lw-text-2">
      {parts.map(part => <li key={part.label} className="flex items-center gap-1.5">
        <i aria-hidden="true" className={cn("size-2 rounded-sm", part.color)} />{part.label}
        <span className="font-lw-mono text-lw-text">{formatTokens(part.totals.tokens)}</span>
        <span>{Math.round(part.totals.tokens / total * 100)}%</span>
      </li>)}
    </ul>
  </div>
}

function Top({ title, rows, link }: { title: string; rows: UsageRow[]; link: (row: UsageRow) => string }) {
  if (rows.length === 0) return null
  return <section className="min-w-0 rounded-lg border border-lw-line bg-lw-surface p-3">
    <SectionLabel>{title}</SectionLabel>
    <ol className="mt-1.5 space-y-1 text-body-dense">
      {rows.map(row => <li key={row.key} className="flex items-baseline justify-between gap-3">
        <Link to={link(row)} className="min-w-0 truncate text-lw-link underline-offset-2 hover:underline" title={row.detail}>{row.label}{row.detail && <span className="text-lw-text-2"> {row.detail}</span>}</Link>
        <span className="shrink-0 font-lw-mono text-xs">{formatTokens(row.tokens)}</span>
      </li>)}
    </ol>
  </section>
}

const th = "px-2 py-2 text-right text-xs font-medium text-lw-text-2 first:pl-3 first:text-left last:pr-3"
const td = "px-2 py-2 text-right align-top font-lw-mono text-xs tabular-nums last:pr-3"

function UsageTable({ report, group, priced, onOpen }: { report: UsageReport; group: UsageGroup; priced: boolean; onOpen?: (row: UsageRow) => void }) {
  const most = Math.max(1, ...report.rows.map(row => row.tokens))
  const wide = "hidden md:table-column"
  return <div className="mt-3 overflow-hidden rounded-lg border border-lw-line bg-lw-surface">
    <table aria-label={`Usage by ${usageGroupLabels[group].toLowerCase()}`} className="w-full table-fixed">
      <colgroup>
        <col /><col className="w-[4.5rem] md:w-20" /><col className={cn(wide, "w-20")} /><col className={cn(wide, "w-20")} />
        <col className={cn(wide, "w-24")} /><col className={cn(wide, "w-24")} /><col className={cn(wide, "w-20")} />{priced && <col className="w-28" />}
      </colgroup>
      <thead><tr>
        <th className={th}>{usageGroupLabels[group]}</th><th className={th}>Tokens</th>
        {["Input", "Output", "Cache read", "Cache write", "Cache hits"].map(name => <th key={name} className={cn(th, "hidden md:table-cell")}>{name}</th>)}
        {priced && <th className={th}>API-equivalent</th>}
      </tr></thead>
      <tbody>{report.rows.map(row => <UsageRows key={row.key} row={row} share={row.tokens / most} group={group} priced={priced} onOpen={onOpen} />)}</tbody>
    </table>
  </div>
}

// Detail is a row's figures where the table has no room for their columns,
// and its shares of the subscriptions' windows.
function Detail({ totals, className }: { totals: UsageTotals; className?: string }) {
  return <div className={cn("text-xs text-lw-text-2", className)}>
    <p className="md:hidden">{formatTokens(totals.input_tokens)} input, {formatTokens(totals.output_tokens)} output, {formatTokens(totals.cache_read_tokens)} cache read, {formatTokens(totals.cache_write_tokens)} cache write, {ratioText(totals.cache_hit_ratio)} hits</p>
    {shareTexts(totals).map(text => <p key={text}>{text}</p>)}
  </div>
}

function UsageRows({ row, share, group, priced, onOpen }: { row: UsageRow; share: number; group: UsageGroup; priced: boolean; onOpen?: (row: UsageRow) => void }) {
  return <>
    <tr className="border-t border-lw-line">
      <td className="min-w-0 py-2 pl-3 pr-2 align-top text-body-dense">
        <RowName row={row} onOpen={onOpen} />
        <div aria-hidden="true" className="mt-1.5 h-1 rounded-full bg-lw-idle-soft"><div className="h-1 rounded-full bg-lw-accent" style={{ width: `${Math.max(share * 100, share > 0 ? 1 : 0)}%` }} /></div>
        <Detail totals={row} className="mt-1.5" />
        {group === "run" && row.run_id && <p className="mt-1 text-xs"><Link to={`/workflows/runs/${encodeURIComponent(row.run_id)}`} className="text-lw-link underline-offset-2 hover:underline">Open run</Link></p>}
        <RowSpread spread={row.run_spread} />
      </td>
      <RowFigures totals={row} priced={priced} />
    </tr>
    {row.versions?.map(version => <tr key={version.digest} className="text-lw-text-2">
      <td className="py-1 pl-6 pr-2 text-xs" title={version.digest}>{version.label}<Detail totals={version} /></td>
      <RowFigures totals={version} priced={priced} className="py-1" />
    </tr>)}
  </>
}

function RowName({ row, onOpen }: { row: UsageRow; onOpen?: (row: UsageRow) => void }) {
  const name = <>
    <span className="min-w-0 break-words">{row.label}</span>
    {row.detail && <span className="mt-0.5 line-clamp-2 block text-xs text-lw-text-2">{row.detail}</span>}
  </>
  if (!onOpen) return <div>{name}</div>
  return <button type="button" onClick={() => onOpen(row)} className="flex w-full min-w-0 items-start gap-1 text-left hover:text-lw-link">
    <span className="min-w-0 flex-1">{name}</span><ChevronRight size={14} aria-hidden="true" className="mt-0.5 shrink-0 text-lw-faint" />
  </button>
}

function RowSpread({ spread }: { spread: UsageRow["run_spread"] }) {
  if (!spread || spread.runs < 2) return null
  return <p className="mt-1 text-xs text-lw-text-2">{spread.runs} runs, median {formatTokens(spread.median_tokens)}, p90 {formatTokens(spread.p90_tokens)}</p>
}

function RowFigures({ totals, priced, className }: { totals: UsageTotals; priced: boolean; className?: string }) {
  const wide = [formatTokens(totals.input_tokens), formatTokens(totals.output_tokens), formatTokens(totals.cache_read_tokens), formatTokens(totals.cache_write_tokens), ratioText(totals.cache_hit_ratio)]
  return <>
    <td className={cn(td, className)}>{formatTokens(totals.tokens)}</td>
    {wide.map((figure, at) => <td key={at} className={cn(td, "hidden md:table-cell", className)}>{figure}</td>)}
    {priced && <td className={cn(td, className)}>{totals.api_equivalent_usd === undefined ? "—" : formatUsd(totals.api_equivalent_usd)}</td>}
  </>
}
