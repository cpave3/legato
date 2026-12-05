import { useState, type ReactNode } from "react"
import { Check, Clipboard, Clock, RefreshCw } from "lucide-react"
import { PageFrame } from "../components/shell/PageFrame"
import { PageHeader } from "../components/shell/PageHeader"
import { EmptyState } from "../components/ui/EmptyState"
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
  return <div role="status" aria-label="Loading report"><div className="h-8 w-56 animate-pulse rounded-md bg-lw-raised motion-reduce:animate-none" /><div className="mt-6 grid gap-3 sm:grid-cols-3">{Array.from({ length: 6 }, (_, i) => <div key={i} className="h-28 animate-pulse rounded-xl bg-lw-surface motion-reduce:animate-none" />)}</div></div>
}

function CopyNotice({ status }: { status: CopyStatus }) {
  if (status === "success") return <p role="status" className="m-0 flex items-center gap-1 text-sm text-lw-live"><Check size={14} aria-hidden="true" />Markdown copied</p>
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
  return <EmptyState icon={Clock} title="No activity recorded for this period" fact="Try an earlier period or a broader range." className="rounded-xl border border-dashed border-lw-line-strong" />
}

function Breakdowns({ envelope, active, onActive }: { envelope: ReportEnvelope; active: Breakdown; onActive: (tab: Breakdown) => void }) {
  return <section className="rounded-xl border border-lw-line bg-lw-surface p-4">
    <div role="tablist" aria-label="Report breakdowns" className="mb-4 flex gap-1 overflow-x-auto border-b border-lw-line">{breakdownTabs(envelope.report).map(tab => <button key={tab.id} role="tab" aria-selected={active === tab.id} onClick={() => onActive(tab.id)} className={`-mb-px min-h-11 whitespace-nowrap border-b-2 px-3 text-sm ${active === tab.id ? "border-lw-accent text-lw-text" : "border-transparent text-lw-text-2 hover:text-lw-text"}`}>{tab.label} <span className="ml-1 rounded-sm bg-lw-raised px-1.5 py-0.5 text-xs tabular-nums">{tab.count}</span></button>)}</div>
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

  const frame = (body: ReactNode, actions?: ReactNode) => <PageFrame width="wide" header={<PageHeader title="Reports" tabs={<ReportTabs />} actions={actions} />}>{body}</PageFrame>
  if (!data && loading) return frame(<ReportSkeleton />)
  if (!data && error) return frame(<InlineNotice variant="error"><p className="m-0">{error}</p><Button variant="outline" size="sm" onClick={retry} className="mt-2">Retry</Button></InlineNotice>)
  if (!data) return frame(null)
  const { report } = data

  return frame(<div className="space-y-6" aria-busy={loading}>
    <div className="space-y-4">
      <CopyNotice status={copy.status} />
      {error && <InlineNotice variant="error"><span>{error}</span><Button variant="outline" size="sm" onClick={retry} className="ml-3">Retry</Button></InlineNotice>}
      <ReportPeriodBar shown={report.period} period={period} offset={offset} onPeriod={kind => { setPeriod(kind); setOffset(0) }} onStep={step => setOffset(value => Math.min(0, value + step))} />
      {loading && <p role="status" className="m-0 flex items-center gap-2 text-xs text-lw-text-2"><RefreshCw aria-hidden="true" className="animate-spin motion-reduce:animate-none" size={14} />Updating report</p>}
    </div>

    <ReportNotices report={report} />

    {hasActivity(report.summary)
      ? <>
        <SummaryCards current={report.summary} previous={data.comparison.summary} comparisonAvailable={data.comparison.activity_available} />
        {report.by_day.length > 0 && <DailyActivity days={report.by_day} />}
        <Breakdowns envelope={data} active={active} onActive={setActive} />
      </>
      : <NoActivity />}
    <BriefOutcomeCounts baseUrl={baseUrl} />
  </div>, <Button variant="outline" size="sm" onClick={copy.copy}><Clipboard aria-hidden="true" size={14} />Copy Markdown</Button>)
}
