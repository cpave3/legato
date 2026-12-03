import type { ReactNode } from "react"
import { ChevronRight } from "lucide-react"
import type { BriefEntry, BriefModel } from "../../lib/briefItems"

// The brief's items in their groups: Needs you, Waiting on the agent and
// Settled shown; Already resolved and Resolved since the last brief folded.

function Group({ title, count, children }: { title: string; count: number; children: ReactNode }) {
  if (count === 0) return null
  return (
    <section aria-label={title} className="space-y-3">
      <h2 className="text-sm font-semibold text-lw-text">{title} <span className="ml-1 font-normal text-lw-text-2">{count}</span></h2>
      {children}
    </section>
  )
}

function Folded({ title, count, aside, children }: { title: string; count: number; aside?: string; children: ReactNode }) {
  if (count === 0) return null
  return (
    <details className="group space-y-3">
      <summary className="flex cursor-pointer list-none flex-wrap items-baseline justify-between gap-x-4 [&::-webkit-details-marker]:hidden">
        <h2 className="inline-flex items-center gap-1.5 text-sm font-semibold text-lw-text">
          <ChevronRight aria-hidden size={14} className="transition-transform group-open:rotate-90" />{title} <span className="ml-1 font-normal text-lw-text-2">{count}</span>
        </h2>
        {aside && <span className="text-xs text-lw-text-2">{aside}</span>}
      </summary>
      <div className="mt-3 space-y-2">{children}</div>
    </details>
  )
}

export function BriefGroups({ model, card }: { model: BriefModel; card: (entry: BriefEntry) => ReactNode }) {
  return <>
    {model.open.length === 0 && (
      <p className="rounded-lg border border-lw-live-soft bg-lw-live-soft p-3 text-sm text-lw-live">{model.carried.length > 0 ? "Nothing new needs you." : "Nothing needs you."}</p>
    )}
    <Group title="Needs you" count={model.needs.length}>{model.needs.map(card)}</Group>
    <Group title="Waiting on the agent" count={model.waiting.length}>{model.waiting.map(card)}</Group>
    <Group title="Settled" count={model.settled.length}><div className="space-y-2">{model.settled.map(card)}</div></Group>
    <Folded title="Already resolved" count={model.carried.length} aside="Unchanged since you settled them">{model.carried.map(card)}</Folded>
    <Folded title="Resolved since the last brief" count={model.resolved.length}>{model.resolved.map(card)}</Folded>
  </>
}
