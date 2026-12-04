import { useState } from "react"
import { Check, Clipboard, RefreshCw } from "lucide-react"
import { Button } from "../components/ui/Button"
import { InlineNotice } from "../components/ui/InlineNotice"
import { ReportTabs } from "../components/ReportTabs"
import { BriefOutcomeCounts } from "../components/BriefOutcomeCounts"
import { BreakdownTable } from "../components/reports/BreakdownTable"
import { DailyActivity } from "../components/reports/DailyActivity"
import { ReportPeriodBar } from "../components/reports/ReportPeriodBar"
import { SummaryCards } from "../components/reports/SummaryCards"
import { breakdownTabs, hasActivity, incomplete, incompleteMark, type Breakdown } from "../components/reports/reportParts"
import { useCopyMarkdown, useReport, type CopyStatus } from "../components/reports/useReport"
import { useServer } from "../hooks/useServer"
import type { Report, ReportEnvelope, ReportPeriodKind } from "../lib/report"

function ReportSkeleton() {
  return <div className="p-8" role="status" aria-label="Loading report"><div className="h-8 w-56 animate-pulse rounded bg-zinc-800" /><div className="mt-6 grid gap-3 sm:grid-cols-3">{Array.from({ length: 6 }, (_, i) => <div key={i} className="h-28 animate-pulse rounded-xl bg-zinc-900" />)}</div></div>
}

function CopyNotice({ status }: { status: CopyStatus }) {
  if (status === "success") return <p role="status" className="flex items-center gap-1 text-sm text-emerald-400"><Check size={14} />Markdown copied</p>
  if (status === "error") return <InlineNotice variant="error">Could not copy Markdown</InlineNotice>
  return null
}

function ReportNotices({ report }: { report: Report }) {
  return <>
    {report.activity_epoch && <InlineNotice>Agent activity is recorded from {new Date(report.activity_epoch).toLocaleString()}. Active time is additive across parallel executions, not elapsed wall-clock time: aggregate working adds every agent and sub-agent working at once, while elapsed counts that time once.</InlineNotice>}
    {(incomplete(report.summary) || report.by_task.some(incomplete)) && <InlineNotice>{incompleteMark} Sub-agent time is not recorded for some of this period: agents from before Legato recorded sub-agents, and agent tools that do not report them (Codex, Chimera without its Legato mod). Those totals are the top-level agents' own time, a lower bound.</InlineNotice>}
  </>
}

function NoActivity() {
  return <section className="rounded-xl border border-dashed border-zinc-800 px-4 py-16 text-center"><h2 className="text-lg font-medium">No activity recorded for this period</h2><p className="mt-2 text-sm text-zinc-500">Try an earlier period or a broader range.</p></section>
}

function Breakdowns({ envelope, active, onActive }: { envelope: ReportEnvelope; active: Breakdown; onActive: (tab: Breakdown) => void }) {
  return <section className="rounded-xl border border-zinc-800 bg-zinc-900/40 p-4">
    <div role="tablist" aria-label="Report breakdowns" className="mb-4 flex gap-1 overflow-x-auto border-b border-zinc-800">{breakdownTabs(envelope.report).map(tab => <button key={tab.id} role="tab" aria-selected={active === tab.id} onClick={() => onActive(tab.id)} className={`whitespace-nowrap border-b-2 px-3 py-2 text-sm ${active === tab.id ? "border-indigo-400 text-indigo-300" : "border-transparent text-zinc-500"}`}>{tab.label} <span className="ml-1 rounded bg-zinc-800 px-1.5 py-0.5 text-xs">{tab.count}</span></button>)}</div>
    <BreakdownTable key={active} active={active} envelope={envelope} />
  </section>
}

export function ReportsPage() {
  const { baseUrl } = useServer()
  const [period, setPeriod] = useState<ReportPeriodKind>("week")
  const [offset, setOffset] = useState(0)
  const [active, setActive] = useState<Breakdown>("tasks")
  const { data, loading, error, retry } = useReport(baseUrl, period, offset)
  const copy = useCopyMarkdown(baseUrl, period, offset)

  if (!data && loading) return <ReportSkeleton />
  if (!data && error) return <div className="p-6"><InlineNotice variant="error"><p>{error}</p><Button variant="outline" onClick={retry} className="mt-2">Retry</Button></InlineNotice></div>
  if (!data) return null
  const { report } = data

  return <div className="flex-1 overflow-y-auto p-4 sm:p-6" aria-busy={loading}>
    <div className="mx-auto max-w-7xl space-y-6">
      <header className="space-y-4">
        <div className="flex flex-wrap items-start justify-between gap-4"><h1 className="text-xl font-semibold">Time &amp; usage</h1><Button variant="outline" onClick={copy.copy}><Clipboard aria-hidden="true" size={16} />Copy Markdown</Button></div>
        <ReportTabs />
        <CopyNotice status={copy.status} />
        {error && <InlineNotice variant="error"><span>{error}</span><Button variant="outline" onClick={retry} className="ml-3">Retry</Button></InlineNotice>}
        <ReportPeriodBar shown={report.period} period={period} offset={offset} onPeriod={kind => { setPeriod(kind); setOffset(0) }} onStep={step => setOffset(value => Math.min(0, value + step))} />
        {loading && <p role="status" className="flex items-center gap-2 text-xs text-zinc-500"><RefreshCw className="animate-spin" size={13} />Updating report</p>}
      </header>

      <ReportNotices report={report} />

      {hasActivity(report.summary)
        ? <>
          <SummaryCards current={report.summary} previous={data.comparison.summary} comparisonAvailable={data.comparison.activity_available} />
          {report.by_day.length > 0 && <DailyActivity days={report.by_day} />}
          <Breakdowns envelope={data} active={active} onActive={setActive} />
        </>
        : <NoActivity />}
      <BriefOutcomeCounts baseUrl={baseUrl} />
    </div>
  </div>
}
