import { cn } from "../lib/utils"
import { activityLabel } from "../lib/agentActivity"

const cellTone: Record<string, string> = {
  working: "bg-lw-live",
  waiting: "bg-lw-needs",
  error: "bg-lw-error",
}

// The quiet strip of the agent lists (LEG-873): each colour mixed toward the
// panel, errors less, and an idle stretch barely there. Its newest stretch
// keeps the full colour, so what the agent does now still reads.
const quietTone: Record<string, string> = {
  working: "bg-[color-mix(in_srgb,var(--color-lw-live)_42%,var(--color-lw-surface))]",
  waiting: "bg-[color-mix(in_srgb,var(--color-lw-needs)_50%,var(--color-lw-surface))]",
  error: "bg-[color-mix(in_srgb,var(--color-lw-error)_70%,var(--color-lw-surface))]",
}

// An agent's recent activity, one slanted cell for each stretch of time, as
// the TUI draws it with ▰ and ▱: lit for a stretch it worked, waited or
// failed, dark for one it was idle. Its name says the same in words. Quiet,
// it is smaller and paler, but for its newest stretch.
export function ActivityBar({ states, className, quiet }: { states?: string[]; className?: string; quiet?: boolean }) {
  if (!states?.length) return null
  const label = activityLabel(states)
  return (
    <div aria-label={label} title={label} role="img" className={cn("flex shrink-0 items-center px-0.5", quiet ? "gap-[2px]" : "gap-[3px]", className)}>
      {states.map((state, index) => {
        const newest = index === states.length - 1
        const tone = quiet && !newest ? quietTone[state] ?? "bg-lw-line" : cellTone[state] ?? (quiet ? "bg-lw-line" : "bg-lw-line-strong")
        return (
          <span
            key={index}
            data-state={state}
            className={cn("shrink-0 -skew-x-[20deg] rounded-[1px]", quiet ? "h-2 w-[5px]" : "h-2.5 w-[7px]", tone)}
          />
        )
      })}
    </div>
  )
}

// How full an agent's context window is: green, amber from 70%, red from 85%.
export function ContextMeter({ share, width = "w-12", suffix }: { share: number; width?: string; suffix?: string }) {
  const tone = share >= 85 ? "text-lw-error" : share >= 70 ? "text-lw-needs" : "text-lw-text-2"
  const fill = share >= 85 ? "bg-lw-error" : share >= 70 ? "bg-lw-needs" : "bg-lw-live"
  return (
    <span role="img" aria-label={`Context ${share}% full`} className="flex shrink-0 items-center gap-1.5 text-[11px] text-lw-text-2">
      ctx
      <span className={cn("flex h-1 overflow-hidden rounded-sm bg-lw-line-strong", width)}>
        <span className={cn("rounded-sm", fill)} style={{ width: `${share}%` }} />
      </span>
      <span className={cn("tabular-nums", tone)}>{share}%{suffix}</span>
    </span>
  )
}
