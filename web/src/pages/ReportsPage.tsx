import { useState } from "react"
import { Check, Clipboard, Clock } from "lucide-react"
import { Button } from "../components/ui/Button"
import { EmptyState } from "../components/ui/EmptyState"
import { InlineNotice } from "../components/ui/InlineNotice"
import { LoadingState } from "../components/ui/LoadingState"
import { fieldFocus } from "../components/ui/fieldFocus"
import { PageFrame } from "../components/shell/PageFrame"
import { PageHeader } from "../components/shell/PageHeader"
import { ReportTabs } from "../components/ReportTabs"
import { BriefOutcomeCounts } from "../components/BriefOutcomeCounts"
import { BreakdownTable } from "../components/reports/BreakdownTable"
import { BreakdownTabs } from "../components/reports/BreakdownTabs"
import { DailyActivity } from "../components/reports/DailyActivity"
import { ReportPeriodBar } from "../components/reports/ReportPeriodBar"
import { SummaryCards } from "../components/reports/SummaryCards"
import { breakdownTabs, hasActivity, incomplete, incompleteMark, type Breakdown } from "../components/reports/reportParts"
import { useCopyMarkdown, useReport, type CopyStatus } from "../components/reports/useReport"
import { useServer } from "../hooks/useServer"
import type { Report, ReportEnvelope, ReportPeriodKind } from "../lib/report"

function CopyNotice({ status }: { status: CopyStatus }) {
  if (status === "success") return <p role="status" className="m-0 flex items-center gap-1 text-sm text-lw-live"><Check aria-hidden="true" size={14} />Markdown copied</p>
  if (status === "error") return <InlineNotice variant="error">Could not copy Markdown</InlineNotice>
  return null
}

// IncompleteNote is the footnote to the † on an aggregate whose sub-agent
// time is not all recorded.
function IncompleteNote({ report }: { report: Report }) {
  if (!incomplete(report.summary) && !report.by_task.some(incomplete)) return null
  return <p className="m-0 max-w-[65ch] text-xs text-lw-text-2">{incompleteMark} Sub-agent time is not recorded for some of this period: agents from before Legato recorded it, Codex, and Chimera without its Legato mod. Those totals are a lower bound.</p>
}

function NoActivity() {
  return <EmptyState icon={Clock} title="No activity in this period" className="rounded-xl border border-lw-line bg-lw-surface" />
}

function Breakdowns({ envelope, active, onActive }: { envelope: ReportEnvelope; active: Breakdown; onActive: (tab: Breakdown) => void }) {
  return <section aria-label="Breakdowns" className="rounded-xl border border-lw-line bg-lw-surface p-4">
    <BreakdownTabs tabs={breakdownTabs(envelope.report)} active={active} onActive={onActive} />
    <div role="tabpanel" id="report-breakdown" aria-labelledby={`report-tab-${active}`} tabIndex={0} className={fieldFocus}>
      <BreakdownTable key={active} active={active} envelope={envelope} />
    </div>
  </section>
}

// ReportsBody is the Time tab under its header: the report once read, with
// what loads and what failed in its place before then.
function ReportsBody({ baseUrl, period, offset, onPeriod, onStep, copyStatus }: {
  baseUrl: string
  period: ReportPeriodKind
  offset: number
  onPeriod: (kind: ReportPeriodKind) => void
  onStep: (step: -1 | 1) => void
  copyStatus: CopyStatus
}) {
  const [active, setActive] = useState<Breakdown>("tasks")
  const { data, loading, error, retry } = useReport(baseUrl, period, offset)
  const failed = error && <div className="flex flex-wrap items-center gap-3">
    <InlineNotice variant="error" className="min-w-0 flex-1">Could not load the report: {error}</InlineNotice>
    <Button variant="outline" size="sm" onClick={retry}>Retry</Button>
  </div>
  if (!data && loading) return <LoadingState label="Loading report" />
  if (!data) return failed || null
  const { report } = data
  return <div className="space-y-6" aria-busy={loading}>
    <CopyNotice status={copyStatus} />
    {failed}
    <ReportPeriodBar shown={report.period} period={period} offset={offset} onPeriod={onPeriod} onStep={onStep} />
    {loading && <LoadingState size="inline" label="Updating report" />}
    {hasActivity(report.summary)
      ? <>
        <div className="space-y-2">
          <SummaryCards current={report.summary} previous={data.comparison.summary} comparisonAvailable={data.comparison.activity_available} epoch={report.activity_epoch || undefined} />
          <IncompleteNote report={report} />
        </div>
        {report.by_day.length > 0 && <DailyActivity days={report.by_day} />}
        <Breakdowns envelope={data} active={active} onActive={setActive} />
      </>
      : <NoActivity />}
    <BriefOutcomeCounts baseUrl={baseUrl} />
  </div>
}

export function ReportsPage() {
  const { baseUrl } = useServer()
  const [period, setPeriod] = useState<ReportPeriodKind>("week")
  const [offset, setOffset] = useState(0)
  const copy = useCopyMarkdown(baseUrl, period, offset)
  return <PageFrame width="wide" header={<PageHeader title="Reports" tabs={<ReportTabs />} actions={<Button variant="outline" size="sm" onClick={copy.copy}><Clipboard aria-hidden="true" size={14} />Copy Markdown</Button>} />}>
    <ReportsBody baseUrl={baseUrl} period={period} offset={offset} copyStatus={copy.status}
      onPeriod={kind => { setPeriod(kind); setOffset(0) }} onStep={step => setOffset(value => Math.min(0, value + step))} />
  </PageFrame>
}
