import { Link } from "react-router-dom"
import { CheckCircle2, CircleHelp } from "lucide-react"
import { age, checkLabel, clock, decisionHref, knownAt, type Mission } from "../../lib/mission"
import type { WorkItem, WorkSource, WorkView } from "../../lib/workItems"
import { cn } from "../../lib/utils"
import { Button } from "../ui/Button"
import { panel, useFold } from "./look"
import { Chip, ItemTitle, More, Section, Why } from "./parts"

type RowProps = { item: WorkItem; rank: number | null; sources: WorkSource[]; now: number; off: boolean }

// DecisionButton opens where an item is decided. It only navigates.
function DecisionButton({ item, check, off }: { item: WorkItem; check: boolean; off: boolean }) {
  const href = decisionHref(item)
  const label = check ? checkLabel(item) : item.decision?.verb ?? "Open"
  const look = { variant: check ? "outline" as const : "primary" as const, className: "w-full min-h-11 text-[13px] @xl:min-h-9 @xl:px-3" }
  const name = `${label}: ${item.key}`
  const keep = `act:${item.task_id}`
  if (off || !href) return <Button {...look} data-keep={keep} aria-label={name} disabled>{label}</Button>
  return (
    <Button asChild {...look}>
      {"external" in href
        ? <a data-keep={keep} aria-label={`${name}, in a new tab`} href={href.external} target="_blank" rel="noopener noreferrer" className="no-underline">{label}</a>
        : <Link data-keep={keep} aria-label={name} to={href.path} className="no-underline">{label}</Link>}
    </Button>
  )
}

function Unblocks({ item }: { item: WorkItem }) {
  const { count, items } = item.unblocks
  if (!count) return <div className="text-xs text-lw-text-2">Unblocks nothing else</div>
  const shown = items.slice(0, 3)
  return (
    <div className="flex flex-wrap items-baseline gap-x-2 text-xs @xl:block">
      <div className="font-semibold text-lw-text">Unblocks {count}</div>
      <div className="flex flex-wrap gap-x-2 font-lw-mono font-medium text-lw-text-2">
        {shown.map((freed) => <span key={freed.task_id}>{freed.key}</span>)}
        {count > shown.length && <span>+{count - shown.length}</span>}
      </div>
    </div>
  )
}

// Row is one decision: a card under the page's narrow width, a row of a grid
// above it, in one order of reading.
function Row({ item, rank, sources, now, off }: RowProps) {
  const last = rank === null
  const why = item.decision?.reason || item.reason
  const wait = age(item.decision?.since, now)
  return (
    <li className="grid grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-x-2 gap-y-1.5 border-t border-lw-line px-3.5 py-3 first:border-t-0 @xl:grid-cols-[1.25rem_minmax(0,1fr)_8rem_4.5rem_8.5rem] @xl:gap-x-3.5 @xl:px-4 @4xl:grid-cols-[1.25rem_minmax(0,1fr)_11.5rem_5rem_9.5rem]">
      <span className="font-lw-mono text-lw-text-2">{last ? <><span aria-hidden="true">–</span><span className="sr-only">Not ranked</span></> : rank}</span>
      <div className="col-span-3 row-start-2 flex min-w-0 flex-col gap-0.5 @xl:col-span-1 @xl:row-start-auto">
        <ItemTitle item={item} />
        <Why>{last && `At ${clock(knownAt(item, sources), now)}: `}{why}</Why>
        {!!item.also?.length && <Why>Also: {item.also.map((each) => each.verb).join(", ")}</Why>}
      </div>
      <div className="col-span-3 row-start-3 @xl:col-span-1 @xl:row-start-auto"><Unblocks item={item} /></div>
      <span className="col-start-3 row-start-1 justify-self-end text-xs text-lw-text-2 @xl:col-start-auto @xl:row-start-auto @xl:justify-self-start">
        {last ? <Chip>Last known</Chip> : wait && <span className="font-lw-mono"><span className="sr-only">Waiting </span>{wait}</span>}
      </span>
      <div className="col-span-3 row-start-4 @xl:col-span-1 @xl:row-start-auto"><DecisionButton item={item} check={last} off={off} /></div>
    </li>
  )
}

function Rows({ items, ranked, sources, now, off }: { items: WorkItem[]; ranked: boolean; sources: WorkSource[]; now: number; off: boolean }) {
  const fold = useFold(items)
  return (
    <div className={cn(panel, ranked ? "border-lw-needs/50" : "border-dashed border-lw-line-strong")}>
      <ol id={fold.id} className="m-0 list-none p-0">
        {fold.shown.map((item, i) => <Row key={item.task_id} item={item} rank={ranked ? i + 1 : null} sources={sources} now={now} off={off} />)}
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
    <div id="mission-needs_you" className="flex scroll-mt-4 flex-col gap-4">
      {needs.length > 0 && <Section id="mission-needs" title="Needs you" tone="needs">
        <Rows items={needs} ranked sources={view.sources} now={now} off={late} />
      </Section>}
      {may.length > 0 && <Section id="mission-may" title={late ? "Needed you" : "May need you"} aside="last known">
        <Rows items={may} ranked={false} sources={view.sources} now={now} off={late} />
      </Section>}
    </div>
  )
}

function Clear({ next }: { next?: string }) {
  return (
    <Section id="mission-needs_you" title="Needs you" tone="needs">
      <div className={cn(panel, "flex items-center gap-3.5 px-5 py-6")}>
        <CheckCircle2 size={22} aria-hidden="true" className="shrink-0 text-lw-live" />
        <div>
          <p className="m-0 text-base font-semibold text-lw-text">Nothing needs you</p>
          {next && <Why>Next likely: {next}.</Why>}
        </div>
      </div>
    </Section>
  )
}

function NotKnown() {
  return (
    <Section id="mission-needs_you" title="Needs you" tone="needs">
      <div className={cn(panel, "flex items-center gap-3.5 border-dashed border-lw-line-strong px-5 py-6")}>
        <CircleHelp size={22} aria-hidden="true" className="shrink-0 text-lw-text-2" />
        <p className="m-0 text-sm text-lw-text">None known. What Legato has not read yet may need you.</p>
      </div>
    </Section>
  )
}
