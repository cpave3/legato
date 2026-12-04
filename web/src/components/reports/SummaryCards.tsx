import { ArrowDown, ArrowUp } from "lucide-react"
import type { ReportSummary } from "../../lib/report"
import { change, summaryMetrics, type Metric } from "./reportParts"

function Delta({ current, previous, available, ratioPoints = false }: Pick<Metric, "current" | "previous" | "available" | "ratioPoints">) {
  if (!available) return <span>Comparison unavailable before activity history began</span>
  const delta = change(current, previous, ratioPoints)
  if (!delta) return <span>— vs previous period</span>
  const up = delta.value > 0
  const Icon = up ? ArrowUp : ArrowDown
  return <span className="inline-flex items-center gap-1"><Icon aria-hidden="true" size={12} /><span className="sr-only">{up ? "Increase" : "Decrease"} </span>{Math.abs(delta.value).toFixed(0)}{delta.unit} vs previous period</span>
}

function MetricCard({ metric }: { metric: Metric }) {
  return <article className="rounded-xl border border-zinc-800 bg-zinc-900/60 p-4">
    <h3 className="text-xs font-medium uppercase tracking-wide text-zinc-500">{metric.label}</h3>
    <p className="mt-2 text-2xl font-semibold text-zinc-100">{metric.value}</p>
    {metric.secondary && <p className="mt-1 text-xs text-zinc-500">{metric.secondary}</p>}
    <p className="mt-2 text-xs text-zinc-400"><Delta {...metric} /></p>
  </article>
}

export function SummaryCards({ current, previous, comparisonAvailable }: { current: ReportSummary; previous: ReportSummary; comparisonAvailable: boolean }) {
  return <section aria-label="Summary" className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
    {summaryMetrics(current, previous, comparisonAvailable).map(metric => <MetricCard key={metric.label} metric={metric} />)}
  </section>
}
