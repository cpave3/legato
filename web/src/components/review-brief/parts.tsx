import { Fragment, type ReactNode } from "react"
import { cn } from "../../lib/utils"
import type { BriefItemState } from "../../lib/briefItems"
import type { ReviewBriefItem } from "../../lib/review"

// Small parts the review brief page and the review queue share (LEG-778).

// BriefText draws a brief's plain text with `code` spans as code: titles,
// why, check and recommendation come from the briefer as text with
// backticks.
export function BriefText({ text }: { text: string }) {
  const parts = text.split(/(`[^`]+`)/g)
  return <>{parts.map((part, i) => part.length > 2 && part.startsWith("`") && part.endsWith("`")
    ? <code key={i} className="rounded bg-lw-raised px-1 py-px font-mono text-[0.9em] text-lw-text">{part.slice(1, -1)}</code>
    : <Fragment key={i}>{part}</Fragment>)}</>
}

export function Kbd({ children, className }: { children: ReactNode; className?: string }) {
  return <kbd className={cn("rounded border border-lw-line px-1 font-mono text-[10px] leading-4 text-lw-text-2", className)}>{children}</kbd>
}

const severityDot: Record<string, string> = { high: "bg-lw-error", medium: "bg-lw-needs", low: "bg-lw-text-2" }
const severityText: Record<string, string> = { high: "text-lw-error", medium: "text-lw-needs", low: "text-lw-text-2" }
const severityWord: Record<string, string> = { high: "High", medium: "Medium", low: "Low" }

export function SeverityDot({ severity, className }: { severity: string; className?: string }) {
  return <span aria-hidden className={cn("inline-block size-2 shrink-0 rounded-full", severityDot[severity] ?? severityDot.low, className)} />
}

export function Severity({ severity }: { severity: ReviewBriefItem["severity"] }) {
  return (
    <span className={cn("inline-flex items-center gap-1.5 font-medium", severityText[severity] ?? severityText.low)}>
      <SeverityDot severity={severity} />{severityWord[severity] ?? severity}
    </span>
  )
}

const stateChip: Partial<Record<BriefItemState, [string, string]>> = {
  needs: ["Needs you", "bg-lw-needs-soft text-lw-needs"],
  answered: ["Answered · needs you", "bg-lw-needs-soft text-lw-needs"],
  waiting: ["Waiting on the agent", "bg-lw-live-soft text-lw-live"],
  acknowledged: ["Acknowledged", "bg-lw-done-soft text-lw-done"],
  flagged: ["Flagged", "bg-lw-raised text-lw-text"],
  carried: ["Already resolved", "bg-lw-raised text-lw-text-2"],
  resolved: ["Resolved", "bg-lw-raised text-lw-text-2"],
}

export function StateChip({ state }: { state: BriefItemState }) {
  const [word, tone] = stateChip[state] ?? ["", ""]
  if (!word) return null
  return <span className={cn("shrink-0 rounded-md px-2 py-0.5 text-xs font-medium", tone)}>{word}</span>
}

// BriefBar is the brief's progress: settled, waiting on the agent, and
// needs you, in proportion. Empty when the brief has no items.
export function BriefBar({ need, waiting, settled, className }: { need: number; waiting: number; settled: number; className?: string }) {
  const total = need + waiting + settled
  if (total === 0) return <div aria-hidden className={cn("h-1 rounded-full bg-lw-raised", className)} />
  return (
    <div aria-hidden className={cn("flex h-1 gap-0.5 overflow-hidden rounded-full", className)}>
      {settled > 0 && <span className="h-full rounded-full bg-lw-done" style={{ flexGrow: settled }} />}
      {waiting > 0 && <span className="h-full rounded-full bg-lw-live" style={{ flexGrow: waiting }} />}
      {need > 0 && <span className="h-full rounded-full bg-lw-needs" style={{ flexGrow: need }} />}
    </div>
  )
}

// BriefLegend names the bar's parts with their counts.
export function BriefLegend({ parts, className }: { parts: { count: number; label: string; tone: string }[]; className?: string }) {
  return (
    <ul aria-label="Progress" className={cn("flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-lw-text-2", className)}>
      {parts.map((part) => (
        <li key={part.label} className="inline-flex items-center gap-1.5">
          <span aria-hidden className={cn("size-2 rounded-sm", part.tone)} />
          <b className="font-semibold tabular-nums text-lw-text">{part.count}</b> {part.label}
        </li>
      ))}
    </ul>
  )
}

export function BriefProgress({ counts, className }: { counts: { need: number; waiting: number; settled: number }; className?: string }) {
  return (
    <div className={cn("flex flex-col gap-2 md:flex-row md:items-center md:gap-4", className)}>
      <BriefBar {...counts} className="w-full md:w-[360px]" />
      <BriefLegend parts={[
        { count: counts.need, label: "need you", tone: "bg-lw-needs" },
        { count: counts.waiting, label: "waiting on the agent", tone: "bg-lw-live" },
        { count: counts.settled, label: "settled", tone: "bg-lw-done" },
      ]} />
    </div>
  )
}
