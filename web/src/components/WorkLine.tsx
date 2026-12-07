import { Link } from "react-router-dom"
import type { MouseEvent } from "react"
import type { AwayOn } from "../lib/board-types"
import type { CardWork } from "../lib/card-work-types"
import { useNow } from "../hooks/useNow"
import { shownWork, workLook, workText, workWhen, workWords, type WorkTone } from "../lib/cardWork"
import { checkLabel, decisionHref, itemLastKnown, stateText } from "../lib/mission"
import { cn } from "../lib/utils"

const tints: Record<WorkTone, string> = { needs: "bg-lw-needs-soft", error: "bg-lw-error-soft", live: "bg-lw-live-soft", done: "bg-lw-done-soft", plain: "bg-lw-idle-soft" }
const inks: Record<WorkTone, string> = { needs: "text-lw-needs", error: "text-lw-error", live: "text-lw-live", done: "text-lw-done", plain: "text-lw-text" }

// WorkLine is the state of an agent's or a run's work item in one line,
// beside its own. Nothing for none.
export function WorkLine({ work, className }: { work?: CardWork; className?: string }) {
  const shown = shownWork(work)
  if (!shown) return null
  const look = workLook(shown)
  const words = workWords(shown)
  const known = itemLastKnown(shown)
  return (
    <span data-testid="work-line" data-lane={shown.lane} title={known ? `Last known · ${workText(shown)}` : workText(shown)} className={cn("flex min-w-0 items-center gap-1.5 text-[11px] leading-4", className)}>
      <span aria-hidden="true" className={cn("shrink-0", inks[look.tone])}>{look.glyph}</span>
      <span className={cn(words.why || known ? "shrink-0" : "min-w-0 truncate", inks[look.tone])}>{words.state}</span>
      {known && <span className="shrink-0 text-lw-text-2">· last known</span>}
      {words.why && <span className="min-w-0 truncate text-lw-text-2">· {words.why}</span>}
    </span>
  )
}

const stop = (event: MouseEvent) => event.stopPropagation()

// decisionTarget is where a card's decision opens. What is decided on a worker
// opens there, where its address is known; bringing a card home is an action
// of the card itself.
function decisionTarget(work: CardWork, away?: AwayOn) {
  const href = decisionHref(work)
  if (!away || !href || "external" in href) return href
  return work.decision?.kind !== "bring_home" && away.url ? { external: away.url } : null
}

// DecisionLink is a decision's one button, where the engine says it opens.
export function DecisionLink({ work, away, className }: { work: CardWork; away?: AwayOn; className?: string }) {
  const href = decisionTarget(work, away)
  if (!href || !work.decision) return null
  const label = work.decision.last_known ? checkLabel(work) : work.decision.verb
  if ("external" in href) return <a href={href.external} target="_blank" rel="noreferrer" onClick={stop} onDoubleClick={stop} className={className}>{label}</a>
  return <Link to={href.path} onClick={stop} onDoubleClick={stop} className={className}>{label}</Link>
}

// WorkStrip is the state of a card's work, why, since when, and the one
// button of a decision.
export function WorkStrip({ work, away, className }: { work?: CardWork; away?: AwayOn; className?: string }) {
  const now = useNow(30_000)
  const shown = shownWork(work)
  if (!shown) return null
  const look = workLook(shown)
  const when = workWhen(shown, now)
  return (
    <div data-testid="work-strip" data-lane={shown.lane} className={cn("flex flex-col gap-0.5 text-xs leading-4", tints[look.tone], className)}>
      <div className="flex items-baseline justify-between gap-2">
        <span className={cn("flex min-w-0 items-baseline gap-1.5 font-medium", inks[look.tone])}><span aria-hidden="true">{look.glyph}</span><span className="[overflow-wrap:anywhere]">{stateText(shown)}</span></span>
        {when.text && <span title={when.title} className="shrink-0 font-lw-mono text-[11px] text-lw-text-2">{when.text}</span>}
      </div>
      {shown.reason && <p className="m-0 line-clamp-3 text-lw-text-2 [overflow-wrap:anywhere]" title={shown.reason}>{shown.reason}</p>}
      <DecisionLink work={shown} away={away} className="inline-flex min-h-11 w-fit max-w-full items-center font-medium text-lw-text underline underline-offset-2 [overflow-wrap:anywhere] hover:text-lw-accent-text md:min-h-0" />
    </div>
  )
}
