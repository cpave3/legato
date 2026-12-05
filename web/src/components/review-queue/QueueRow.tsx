import type { ReactNode } from "react"
import { Check, ChevronRight, ClipboardList, Map as MapIcon } from "lucide-react"
import { Link } from "react-router-dom"
import { BriefBar, Severity } from "../review-brief/parts"
import { Button } from "../ui/Button"
import { clock } from "../../lib/briefItems"
import { ago, entryLabel, isBriefEntry, type QueueGroup } from "../../lib/reviewQueueGroups"
import { reviewQueueHref, reviewQueueKey, type ReviewQueueItem } from "../../lib/review"
import { cn } from "../../lib/utils"

// One row of the review queue (LEG-778): title, meta and the entry's top
// line; what it asks of you with the brief's bar; and Complete for a brief
// that needs nothing.

function plural(n: number, one: string, many: string) {
  return `${n} ${n === 1 ? one : many}`
}

// Chip is one thing an entry asks of you, in the brief page's colours.
function Chip({ tone, children }: { tone: "needs" | "answer" | "wait" | "quiet"; children: ReactNode }) {
  const tones = { needs: "bg-lw-needs-soft text-lw-needs", answer: "bg-lw-accent-soft text-lw-accent-text", wait: "bg-lw-live-soft text-lw-live", quiet: "bg-lw-idle-soft text-lw-text-2" }
  return <span className={cn("inline-flex h-[22px] items-center whitespace-nowrap rounded-md px-2 text-xs font-medium", tones[tone])}>{children}</span>
}

function Status({ item }: { item: ReviewQueueItem }) {
  const need = item.brief_need ?? item.brief_count ?? 0
  const answered = item.brief_answered ?? 0
  const waiting = item.brief_waiting ?? 0
  const chips: ReactNode[] = []
  if (!isBriefEntry(item) && item.status !== "capturing") {
    if (item.unreviewed > 0) chips.push(<Chip key="steps" tone="needs">{plural(item.unreviewed, "step", "steps")} to review</Chip>)
    if (item.brief_id) chips.push(need + answered > 0 ? <Chip key="brief" tone="needs">Brief: {need + answered} {need + answered === 1 ? "needs" : "need"} you</Chip> : <Chip key="brief" tone="quiet">Brief: nothing needs you</Chip>)
    return <>{chips}</>
  }
  if (need > 0) chips.push(<Chip key="need" tone="needs">{need} {need === 1 ? "needs" : "need"} you</Chip>)
  if (answered > 0) chips.push(<Chip key="answer" tone="answer">{plural(answered, "new answer", "new answers")}</Chip>)
  if (waiting > 0) chips.push(<Chip key="wait" tone="wait">{waiting} waiting on the agent</Chip>)
  if (chips.length === 0 && item.status !== "capturing") chips.push(<Chip key="none" tone="quiet">Nothing needs you</Chip>)
  return <>{chips}</>
}

// TopLine is the entry's third line: its most severe item that needs you,
// the question it waits on, or why nothing needs you.
function TopLine({ item, group }: { item: ReviewQueueItem; group: QueueGroup }) {
  if (item.brief_top) {
    return <p className="mt-1.5 flex min-w-0 items-center gap-1.5 text-xs text-lw-text-2">
      <Severity severity={item.brief_top.severity} /><span aria-hidden>·</span><span className="truncate text-lw-text">{item.brief_top.title.replace(/`/g, "")}</span>
    </p>
  }
  if (group === "waiting") {
    const asked = item.brief_asked_at ? `Asked ${clock(item.brief_asked_at)}` : "Asked"
    return <p className="mt-1.5 flex items-center gap-1.5 text-xs text-lw-text-2"><span aria-hidden className="size-1.5 rounded-full bg-lw-live" />{asked}{item.agent_state === "working" ? ", and the agent is working on it" : ""}</p>
  }
  if (isBriefEntry(item) && group === "nothing") {
    return <p className="mt-1.5 text-xs text-lw-text-2">{item.nothing_needed ? `The briefer found nothing for you${item.revision ? ` in revision ${item.revision}` : ""}` : "Every item is settled"}</p>
  }
  return item.summary ? <p className="mt-1.5 truncate text-xs text-lw-text-2">{item.summary}</p> : null
}

// RowMeta is the row's task, kind, pull requests and age.
function RowMeta({ item }: { item: ReviewQueueItem }) {
  const brief = item.revision ? `Brief, rev ${item.revision}` : "Brief"
  return (
    <p className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5 text-xs text-lw-text-2 max-md:mb-0.5 md:order-2 md:mt-0.5">
      <span className="font-mono">{item.task_id}</span>
      <span aria-hidden>·</span>
      {isBriefEntry(item)
        ? <span className="inline-flex items-center gap-1"><ClipboardList size={12} /><span className="max-md:hidden">{brief}</span><span className="md:hidden">{brief.replace(",", "")}</span></span>
        : <span className="inline-flex items-center gap-1"><MapIcon size={12} /> {item.status === "capturing" ? "Tour, still being written" : "Guided tour"}</span>}
      {item.prs && item.prs.length > 0 && <span className="hidden items-center gap-1.5 md:inline-flex"><span aria-hidden>·</span>{item.prs.map((n) => <span key={n} className="font-mono text-lw-link">#{n}</span>)}</span>}
      {item.activity_at && <><span aria-hidden>·</span><time dateTime={item.activity_at}><span className="max-md:hidden">Ready </span>{ago(item.activity_at)}</time></>}
    </p>
  )
}

// RowSide is what the entry asks of you, over its brief's bar.
function RowSide({ item }: { item: ReviewQueueItem }) {
  const need = (item.brief_need ?? item.brief_count ?? 0) + (item.brief_answered ?? 0)
  return <>
    <div className="flex flex-wrap gap-1.5"><Status item={item} /></div>
    {(item.brief_id || isBriefEntry(item)) && <BriefBar need={need} waiting={item.brief_waiting ?? 0} settled={item.brief_settled ?? 0} className="w-full max-w-[220px]" />}
  </>
}

type RowProps = {
  item: ReviewQueueItem
  group: QueueGroup
  focused: boolean
  selected: boolean
  selecting: boolean
  busy: boolean
  onToggle: () => void
  onFocus: () => void
  onComplete: () => void
}

export function QueueRow({ item, group, focused, selected, selecting, busy, onToggle, onFocus, onComplete }: RowProps) {
  const completable = isBriefEntry(item) && group === "nothing" && !selecting
  const name = entryLabel(item)
  return (
    <li data-queue-row={reviewQueueKey(item)}
      className={cn("group relative border-t border-lw-line first:border-t-0 md:grid md:grid-cols-[36px_minmax(0,1fr)_380px_120px] md:items-center",
        selected ? "bg-lw-accent-soft" : focused ? "bg-lw-selected" : "hover:bg-lw-raised", selecting && "max-md:grid max-md:grid-cols-[40px_minmax(0,1fr)]")}>
      {focused && <span aria-hidden className="pointer-events-none absolute inset-0 rounded-[inherit] ring-1 ring-inset ring-lw-accent-ring" />}
      <label className={cn("relative z-10 flex items-center justify-center self-stretch md:pl-1", !selecting && "max-md:hidden")}>
        <input type="checkbox" aria-label={`Select ${name}`} checked={selected} onChange={onToggle}
          className={cn("size-4 cursor-pointer accent-lw-accent max-md:size-5", !(selecting || selected || focused) && "opacity-0 focus-visible:opacity-100 group-hover:opacity-100")} />
      </label>
      <Link to={reviewQueueHref(item)} onFocus={onFocus} className={cn("relative flex min-w-0 flex-col px-4 py-3 md:px-0 md:pr-4", completable && "max-md:pr-32")}>
        <RowMeta item={item} />
        <h3 className="text-base font-semibold leading-snug text-lw-text md:order-1 md:truncate md:text-sm">{name}</h3>
        <div className="mt-2 flex flex-wrap gap-1.5 md:hidden"><Status item={item} /></div>
        <div className="min-w-0 md:order-3"><TopLine item={item} group={group} /></div>
      </Link>
      <div className="hidden flex-col items-start gap-2 py-3 pr-4 md:flex"><RowSide item={item} /></div>
      <div className={cn("flex justify-end px-4 pb-3 md:p-0 md:pr-4", !completable && "max-md:hidden")}>
        {completable
          ? <Button variant="outline" size="sm" disabled={busy} onClick={onComplete} className="max-md:absolute max-md:right-3 max-md:top-3 max-md:z-10"><Check size={13} /> Complete</Button>
          : <ChevronRight aria-hidden size={16} className="text-lw-text-2 group-hover:text-lw-text" />}
      </div>
    </li>
  )
}

