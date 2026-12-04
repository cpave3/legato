import type { ReportDay } from "../../lib/report"
import { activitySegments, dayTimes, formatDate, totalSeconds } from "./reportParts"

export function DailyActivity({ days }: { days: ReportDay[] }) {
  // Every bar is drawn on the busiest day's scale.
  const maximum = Math.max(1, ...days.map(totalSeconds))
  return <section className="rounded-xl border border-zinc-800 bg-zinc-900/40 p-4" aria-labelledby="daily-activity-title">
    <div className="flex flex-wrap items-center justify-between gap-3">
      <h2 id="daily-activity-title" className="font-semibold">Daily activity</h2>
      <div className="flex gap-4 text-xs text-zinc-400">{activitySegments.map(segment => <span key={segment.field} className="flex items-center gap-1.5"><i className={`size-2 rounded-sm ${segment.colour}`} />{segment.label}</span>)}</div>
    </div>
    <div className="mt-4 space-y-4">
      {days.map(day => {
        const times = dayTimes(day)
        return <div key={day.date} role="img" aria-label={`${formatDate(day.date)}: ${times.join(", ")}`}>
          <div className="mb-1 flex justify-between gap-3 text-xs"><span className="text-zinc-300">{formatDate(day.date)}</span><span className="text-zinc-500">{times.join(" · ")}</span></div>
          <div className="flex h-3 overflow-hidden rounded-full bg-zinc-800">{activitySegments.map(segment => <span key={segment.field} className={segment.colour} style={{ width: `${day[segment.field] / maximum * 100}%` }} />)}</div>
        </div>
      })}
    </div>
  </section>
}
