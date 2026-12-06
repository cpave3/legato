import type { ReportDay } from "../../lib/report"
import { activitySegments, dayTimes, formatDate, totalSeconds } from "./reportParts"

export function DailyActivity({ days }: { days: ReportDay[] }) {
  // Every bar is drawn on the busiest day's scale.
  const maximum = Math.max(1, ...days.map(totalSeconds))
  return <section className="rounded-xl border border-lw-line bg-lw-surface p-4" aria-labelledby="daily-activity-title">
    <div className="flex flex-wrap items-center justify-between gap-3">
      <h2 id="daily-activity-title" className="m-0 text-base font-semibold">Daily activity</h2>
      <div className="flex gap-4 text-xs text-lw-text-2">{activitySegments.map(segment => <span key={segment.field} className="flex items-center gap-1.5"><i aria-hidden="true" className={`size-2 rounded-sm ${segment.colour}`} />{segment.label}</span>)}</div>
    </div>
    <div className="mt-4 space-y-4">
      {days.map(day => {
        const times = dayTimes(day)
        return <div key={day.date} role="img" aria-label={`${formatDate(day.date)}: ${times.join(", ")}`}>
          <div className="mb-1 flex flex-wrap justify-between gap-x-3 text-xs"><span className="text-lw-text">{formatDate(day.date)}</span><span className="tabular-nums text-lw-text-2">{times.join(", ")}</span></div>
          <div className="flex h-3 overflow-hidden rounded-full bg-lw-idle-soft">{activitySegments.map(segment => <span key={segment.field} className={segment.colour} style={{ width: `${day[segment.field] / maximum * 100}%` }} />)}</div>
        </div>
      })}
    </div>
  </section>
}
