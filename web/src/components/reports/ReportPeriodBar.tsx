import { ArrowLeft, ArrowRight } from "lucide-react"
import type { ReportPeriod, ReportPeriodKind } from "../../lib/report"
import { cn } from "../../lib/utils"
import { Button } from "../ui/Button"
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
  return <div className="flex flex-col gap-3 rounded-xl border border-lw-line bg-lw-surface p-3 sm:flex-row sm:items-center sm:justify-between">
    <div role="group" aria-label="Report period" className="flex self-start rounded-lg border border-lw-line bg-lw-ground p-1">{kinds.map(kind => <button key={kind} type="button" onClick={() => onPeriod(kind)} aria-pressed={period === kind}
      className={cn("min-h-9 rounded-md px-3 text-sm transition-colors", period === kind ? "bg-lw-selected font-medium text-lw-text shadow-[var(--shadow-lw-control)]" : "text-lw-text-2 hover:text-lw-text")}>{periodLabels[kind]}</button>)}</div>
    <div className="flex items-center justify-between gap-3">
      <Button variant="ghost" size="icon" aria-label="Previous period" onClick={() => onStep(-1)}><ArrowLeft aria-hidden="true" size={16} /></Button>
      <div className="min-w-0 text-center"><h2 className="m-0 text-base font-semibold">{shown.label}</h2><p className="m-0 mt-0.5 text-xs text-lw-text-2">{formatRange(shown.start, shown.end)}</p></div>
      <Button variant="ghost" size="icon" aria-label="Next period" disabled={offset === 0} onClick={() => onStep(1)}><ArrowRight aria-hidden="true" size={16} /></Button>
    </div>
  </div>
}
