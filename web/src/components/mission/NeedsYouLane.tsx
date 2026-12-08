import { useState } from "react"
import { CheckCircle2, CircleHelp, Layers } from "lucide-react"
import { age, clock, decisionContext, knownAt, type Mission } from "../../lib/mission"
import type { WorkItem, WorkSource, WorkView } from "../../lib/workItems"
import { cn } from "../../lib/utils"
import { ActSaid, DecisionAction } from "./act/DecisionAction"
import { panel, useFold } from "./look"
import { Chip } from "../ui/Chip"
import { DisclosureIcon } from "../ui/DisclosureIcon"
import { ItemTitle, LastKnown, More, Section, Why } from "./parts"
import { RowInspectDrawer } from "./RowInspectDrawer"

type RowProps = {
  item: WorkItem
  ranked: boolean
  expanded: boolean
  onToggle: () => void
  sources: WorkSource[]
  now: number
}

// Inline Unblocks chip, rendered ONLY when downstream items wait on this one
// (LEG-1025: replaces the permanent 184px "Unblocks nothing else" column).
function UnblocksBadge({ item }: { item: WorkItem }) {
  const { count, items } = item.unblocks
  if (!count) return null
  const shown = items.slice(0, 3)
  return (
    <span className="inline-flex shrink-0 items-center gap-1 rounded-sm bg-lw-accent-soft px-1.5 py-0.5 text-xs font-medium text-lw-accent-text">
      <Layers size={12} aria-hidden="true" className="shrink-0" />
      <span>Unblocks {count}</span>
      <span className="font-lw-mono">
        {shown.map((freed) => freed.key).join(", ")}
        {count > shown.length && ` +${count - shown.length}`}
      </span>
    </span>
  )
}

// Reason is why a row waits on you (deduplicated against the action verb), or
// what was pressed of it.
function Reason({ item, at }: { item: WorkItem; at: string }) {
  const { decision } = item
  if (!decision) return <Why>{item.reason}</Why>
  const summary = decisionContext(item)
  return <>
    {!decision.waiting && summary && <Why>{at && `At ${at}: `}{summary}</Why>}
    <ActSaid item={item} decision={decision} />
  </>
}

// Row is one decision in the focused dense list, with an expandable inline
// inspect drawer for live agent (LEG-799), PR checks, and conditions.
function Row({ item, ranked, expanded, onToggle, sources, now }: RowProps) {
  const last = !ranked
  const wait = age(item.decision?.since, now)
  const brief = item.decision?.kind === "brief"
  const titleExtras = (
    <>
      {brief && <Chip tone="needs">Brief</Chip>}
      <UnblocksBadge item={item} />
    </>
  )

  return (
    <li
      data-decision={brief ? "brief" : undefined}
      className={cn(
        "border-t border-lw-line first:border-t-0",
        brief && "bg-[linear-gradient(90deg,var(--color-lw-needs-soft),transparent_40%)]",
      )}
    >
      <div className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-2.5 gap-y-2 px-3.5 py-2.5 transition-colors hover:bg-lw-raised @xl:grid-cols-[1.75rem_minmax(0,1fr)_auto] @xl:gap-x-3 @xl:px-4">
        <button
          type="button"
          aria-expanded={expanded}
          aria-label={`Inspect ${item.key}`}
          data-keep={`inspect:${item.task_id}`}
          onClick={onToggle}
          className="col-start-2 row-start-2 inline-flex size-11 shrink-0 items-center justify-center rounded-md text-lw-text-2 transition-colors hover:bg-lw-selected hover:text-lw-text @max-xl:border @max-xl:border-lw-line-strong @xl:col-start-1 @xl:row-start-1 @xl:size-7"
        >
          <DisclosureIcon open={expanded} size={14} />
        </button>

        <div className="col-span-2 row-start-1 flex min-w-0 flex-col gap-0.5 @xl:col-span-1 @xl:col-start-2 @xl:row-start-1">
          <div className="flex min-w-0 flex-wrap items-baseline justify-between gap-x-2 gap-y-1">
            <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-1">
              <ItemTitle item={item} />
              {titleExtras}
            </div>
            <span className="shrink-0 text-xs text-lw-text-2 tabular-nums @xl:hidden">
              {last ? <LastKnown /> : wait && <span className="font-lw-mono"><span className="sr-only">Waiting </span>{wait}</span>}
            </span>
          </div>
          <Reason item={item} at={last ? clock(knownAt(item, sources), now) : ""} />
          {!!item.also?.length && <Why>Also: {item.also.map((each) => each.verb).join(", ")}</Why>}
        </div>

        <div className="col-start-1 row-start-2 flex items-center gap-2 @xl:col-start-3 @xl:row-start-1 @xl:gap-3">
          <span className="hidden min-w-8 text-right text-xs text-lw-text-2 tabular-nums @xl:inline">
            {last ? <LastKnown /> : wait && <span className="font-lw-mono"><span className="sr-only">Waiting </span>{wait}</span>}
          </span>
          <div className="min-w-0 flex-1 @xl:w-36 @xl:flex-none">
            {item.decision && <DecisionAction item={item} decision={last ? { ...item.decision, last_known: true } : item.decision} place="row" />}
          </div>
        </div>
      </div>
      {expanded && <RowInspectDrawer item={item} />}
    </li>
  )
}

function Rows({ items, ranked, sources, now }: { items: WorkItem[]; ranked: boolean; sources: WorkSource[]; now: number }) {
  const fold = useFold(items, 15)
  const [expandedId, setExpandedId] = useState<string | null>(null)
  return (
    <div className={cn(panel, ranked ? "border-lw-needs/50" : "border-dashed border-lw-line-strong")}>
      <ol id={fold.id} className="m-0 list-none p-0">
        {fold.shown.map((item) => (
          <Row
            key={item.task_id}
            item={item}
            ranked={ranked}
            expanded={expandedId === item.task_id}
            onToggle={() => setExpandedId((cur) => cur === item.task_id ? null : item.task_id)}
            sources={sources}
            now={now}
          />
        ))}
      </ol>
      <More fold={fold.more} />
    </div>
  )
}

// NeedsYouLane is what only the operator can do, ranked; and, apart, what
// was so when a source that is behind was last read.
export function NeedsYouLane({ mission, view, now }: { mission: Mission; view: WorkView; now: number }) {
  const { needs, may, late, clear } = mission
  if (!needs.length && !may.length) return clear ? <Clear next={view.needs_you.next?.text} /> : <NotKnown />
  return (
    <div id="mission-needs_you" className="flex scroll-mt-4 flex-col gap-5">
      {needs.length > 0 && (
        <section id="mission-needs" aria-labelledby="mission-needs-title" className="flex min-w-0 flex-col gap-2">
          <h2 id="mission-needs-title" className="sr-only">Needs you</h2>
          <Rows items={needs} ranked sources={view.sources} now={now} />
        </section>
      )}
      {may.length > 0 && (
        <Section id="mission-may" title={late ? "Needed you" : "May need you"} aside="last known">
          <Rows items={may} ranked={false} sources={view.sources} now={now} />
        </Section>
      )}
    </div>
  )
}

function Clear({ next }: { next?: string }) {
  return (
    <section id="mission-needs_you" aria-labelledby="mission-needs-clear" className="flex min-w-0 flex-col gap-2">
      <h2 id="mission-needs-clear" className="sr-only">Needs you</h2>
      <div className={cn(panel, "flex items-center gap-3.5 px-5 py-6")}>
        <CheckCircle2 size={22} aria-hidden="true" className="shrink-0 text-lw-live" />
        <div>
          <p className="m-0 text-base font-semibold text-lw-text">Nothing needs you</p>
          {next && <Why>Next likely: {next}.</Why>}
        </div>
      </div>
    </section>
  )
}

function NotKnown() {
  return (
    <section id="mission-needs_you" aria-labelledby="mission-needs-unknown" className="flex min-w-0 flex-col gap-2">
      <h2 id="mission-needs-unknown" className="sr-only">Needs you</h2>
      <div className={cn(panel, "flex items-center gap-3.5 border-dashed border-lw-line-strong px-5 py-6")}>
        <CircleHelp size={22} aria-hidden="true" className="shrink-0 text-lw-text-2" />
        <p className="m-0 text-sm text-lw-text">None known. What Legato has not read yet may need you.</p>
      </div>
    </section>
  )
}
