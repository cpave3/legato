import { useEffect, useState } from "react"
import { reviewBriefOutcomeCounts, type ReviewBriefOutcomeCount } from "../lib/review"
import { briefOutcomeRows } from "../lib/briefOutcomes"

// BriefOutcomeCounts shows what you did with review brief items, by kind
// (review brief 3/3): a kind you only ever acknowledge is noise the briefer
// can be tuned away from; one you ask about or flag earns its place. Nothing
// is shown before any brief.

export function BriefOutcomeCounts({ baseUrl }: { baseUrl: string }) {
  const [counts, setCounts] = useState<ReviewBriefOutcomeCount[] | null>(null)
  useEffect(() => {
    let live = true
    reviewBriefOutcomeCounts(baseUrl).then((got) => { if (live) setCounts(got) }).catch(() => { if (live) setCounts([]) })
    return () => { live = false }
  }, [baseUrl])
  const rows = briefOutcomeRows(counts ?? [])
  if (rows.length === 0) return null
  const th = "px-3 py-2 text-left text-xs font-medium text-lw-text-2"
  const td = "px-3 py-2 text-sm tabular-nums text-lw-text"
  return (
    <section aria-labelledby="brief-outcomes-title" className="rounded-xl border border-lw-line bg-lw-surface p-4">
      <h2 id="brief-outcomes-title" className="m-0 mb-3 text-base font-semibold">Review brief items by kind</h2>
      <div className="overflow-x-auto">
        <table aria-label="Review brief items by kind" className="w-full">
          <thead><tr><th className={th}>Kind</th><th className={th}>Acknowledged</th><th className={th}>Asked</th><th className={th}>Flagged</th><th className={th}>Not yet</th></tr></thead>
          <tbody>{rows.map((row) => <tr key={row.kind} className="border-t border-lw-line"><td className={td}>{row.label}</td><td className={td}>{row.acknowledged}</td><td className={td}>{row.asked}</td><td className={td}>{row.flagged}</td><td className={td}>{row.open}</td></tr>)}</tbody>
        </table>
      </div>
    </section>
  )
}
