import { ArrowLeft, ArrowRight } from "lucide-react"
import type { ReportPeriod, ReportPeriodKind } from "../../lib/report"
import { formatRange, periodLabels } from "./reportParts"

const kinds: ReportPeriodKind[] = ["day", "week", "month"]

/** The period's length, and steps back and forward through periods; offset 0 is the current one. */
export function ReportPeriodBar({ shown, period, offset, onPeriod, onStep }: {
  shown: ReportPeriod
  period: ReportPeriodKind
  offset: number
  onPeriod: (kind: ReportPeriodKind) => void
  onStep: (step: -1 | 1) => void
}) {
  return <div className="flex flex-col gap-3 rounded-xl border border-zinc-800 bg-zinc-900/40 p-3 sm:flex-row sm:items-center sm:justify-between">
    <div className="flex rounded-lg bg-zinc-950 p-1" aria-label="Report period">{kinds.map(kind => <button key={kind} onClick={() => onPeriod(kind)} aria-pressed={period === kind} className={`min-h-11 rounded-md px-3 py-1.5 text-sm capitalize ${period === kind ? "bg-zinc-700 text-[var(--theme-text,#fff)]" : "text-zinc-500"}`}>{periodLabels[kind]}</button>)}</div>
    <div className="flex items-center justify-between gap-3">
      <button aria-label="Previous period" onClick={() => onStep(-1)} className="min-h-11 min-w-11 shrink-0 rounded p-2 hover:bg-zinc-800"><ArrowLeft size={17} /></button>
      <div className="min-w-0 text-center"><h2 className="font-medium">{shown.label}</h2><p className="mt-0.5 text-xs text-zinc-500">{formatRange(shown.start, shown.end)}</p></div>
      <button aria-label="Next period" disabled={offset === 0} onClick={() => onStep(1)} className="min-h-11 min-w-11 shrink-0 rounded p-2 hover:bg-zinc-800 disabled:opacity-30"><ArrowRight size={17} /></button>
    </div>
  </div>
}
