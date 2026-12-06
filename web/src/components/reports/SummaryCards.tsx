import { ArrowDown, ArrowUp } from "lucide-react"
import type { ReportSummary } from "../../lib/report"
import { SectionLabel } from "../ui/SectionLabel"
import { change, formatEpoch, summaryMetrics, type Metric } from "./reportParts"

// A change on the previous period. A previous period from before activity
// was recorded has nothing to compare with, and says from when it has.
function Delta({ current, previous, available, ratioPoints = false, epoch }: Pick<Metric, "current" | "previous" | "available" | "ratioPoints"> & { epoch?: string }) {
  if (!available) return <span>{epoch ? `Not recorded before ${formatEpoch(epoch)}` : "No earlier record to compare"}</span>
  const delta = change(current, previous, ratioPoints)
  if (!delta) return <span>— vs previous period</span>
  const up = delta.value > 0
  const Icon = up ? ArrowUp : ArrowDown
  return <span className="inline-flex items-center gap-1"><Icon aria-hidden="true" size={12} /><span className="sr-only">{up ? "Increase" : "Decrease"} </span>{Math.abs(delta.value).toFixed(0)}{delta.unit} vs previous period</span>
}

function MetricCard({ metric, epoch }: { metric: Metric; epoch?: string }) {
  return <article className="min-w-0 rounded-lg border border-lw-line bg-lw-surface p-3">
    <SectionLabel as="h3">{metric.label}</SectionLabel>
    <p className="m-0 mt-1 text-xl font-semibold tabular-nums">{metric.value}</p>
    {metric.secondary && <p className="m-0 mt-0.5 text-xs text-lw-text-2">{metric.secondary}</p>}
    <p className="m-0 mt-2 text-xs text-lw-text-2"><Delta {...metric} epoch={epoch} /></p>
  </article>
}

export function SummaryCards({ current, previous, comparisonAvailable, epoch }: { current: ReportSummary; previous: ReportSummary; comparisonAvailable: boolean; epoch?: string }) {
  return <section aria-label="Summary" className="grid grid-cols-2 gap-2 lg:grid-cols-4">
    {summaryMetrics(current, previous, comparisonAvailable).map(metric => <MetricCard key={metric.label} metric={metric} epoch={epoch} />)}
  </section>
}
