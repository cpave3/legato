import type { ReactNode } from "react"
import { Link } from "react-router-dom"
import type { AttentionItem } from "../../lib/attention"
import { decisionOf, type StreamDecision } from "../../lib/attentionDecision"
import { clock, knownAt } from "../../lib/mission"
import { shortAge } from "../../lib/needsYou"
import { entryCard } from "../../lib/needsYouIcons"
import type { WorkItem, WorkSource } from "../../lib/workItems"
import { useNow } from "../../hooks/useNow"
import { useWorkNow } from "../../hooks/useWorkNow"
import { ActsProvider } from "../mission/act/ActsProvider"
import { ActSaid, DecisionAction } from "../mission/act/DecisionAction"
import { Chip, KeepPlace } from "../mission/parts"
import { EntryHead } from "../needsYou/NeedsYouRow"

// The work's decisions in Attention: each is made as on Mission Control, and
// nothing here says whether it needs the operator.

// What the work rests on, as it was last read, and when that is looked at.
export interface Seen { sources: WorkSource[]; now: number }

// DecisionActs is what the decisions of some items act through.
// It scrolls them, and keeps the focus and the place as they move.
export function DecisionActs({ items, className, children }: { items: AttentionItem[]; className?: string; children: (seen: Seen) => ReactNode }) {
  const decisions = items.flatMap((item) => decisionOf(item) ?? [])
  const now = useNow(10_000)
  const work = useWorkNow(now, "The decisions below are", decisions.length > 0)
  const acted = decisions.map(({ item }) => ({ ...work.view?.items.find((each) => each.task_id === item.task_id), ...item }))
  return (
    <KeepPlace className={className}><ActsProvider items={acted} off={work.off}>
      {work.late && decisions.length > 0 && <p role="status" className="m-0 rounded-lg border border-lw-needs/50 bg-lw-needs-soft px-3 py-2 text-xs leading-snug text-lw-text"><b className="font-semibold">{work.late.title}</b> {work.late.detail}</p>}
      {children({ sources: work.view?.sources ?? [], now })}
    </ActsProvider></KeepPlace>
  )
}

// Reason is why, as of when it is known, or what was pressed.
function Reason({ item, decision, seen }: { item: WorkItem; decision: StreamDecision; seen: Seen }) {
  const at = decision.last_known ? `At ${clock(knownAt(item, seen.sources), seen.now)}: ` : ""
  return <>
    {!decision.waiting && <p className="m-0 break-words text-xs leading-snug text-lw-text-2">{at}{decision.reason || item.reason}</p>}
    <ActSaid item={item} decision={decision} />
  </>
}

// DecisionBody is what a decision asks, and its button.
export function DecisionBody({ item, seen }: { item: AttentionItem; seen: Seen }) {
  const of = decisionOf(item)
  if (!of) return null
  const frees = of.decision.waiting ? 0 : of.decision.unblocks?.count ?? 0
  return <>
    <Reason {...of} seen={seen} />
    <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1.5">
      <DecisionAction {...of} place="stream" />
      {frees > 0 && <span className="text-xs text-lw-text-2">Unblocks {frees}</span>}
    </div>
  </>
}

// DecisionRow is a decision as an entry of the stream.
export function DecisionRow({ item, seen, here }: { item: AttentionItem; seen: Seen; here?: boolean }) {
  const when = item.decision?.last_known ? <Chip>Last known</Chip> : <span>· {shortAge(item.decision?.since ?? item.updated_at)}</span>
  return (
    <article aria-label={item.title} data-here={here ? "true" : undefined} className={entryCard(here === true)}>
      <EntryHead item={item} here={here} when={when} />
      <Link data-keep={`title:${item.work?.task_id}`} to={item.work_href ?? ""} className="m-0 break-words text-[13px] font-semibold leading-snug text-lw-text no-underline hover:underline">{item.title}</Link>
      <DecisionBody item={item} seen={seen} />
    </article>
  )
}
