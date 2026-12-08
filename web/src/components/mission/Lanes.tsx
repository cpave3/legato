import { useState } from "react"
import { Link } from "react-router-dom"
import { AlertTriangle, ChevronRight, Info, RefreshCw } from "lucide-react"
import { age, clock, itemLastKnown, laneWords, movingDetail, stateText, type MissionGroup } from "../../lib/mission"
import type { WorkItem } from "../../lib/workItems"
import { cn } from "../../lib/utils"
import { NudgeButton } from "./Nudge"
import { useNudge } from "./useNudge"
import { Chip } from "../ui/Chip"
import { DisclosureIcon } from "../ui/DisclosureIcon"
import { chipTone, panel, useFold, type Tone } from "./look"
import { ItemTitle, LastKnown, More, Why } from "./parts"
import { RowInspectDrawer } from "./RowInspectDrawer"

const rowLook = "flex flex-wrap items-center gap-x-3.5 gap-y-2 border-t border-lw-line px-4 py-2.5 transition-colors first:border-t-0 hover:bg-lw-raised"

function EmptyTab({ message }: { message: string }) {
  return <div className={cn(panel, "px-5 py-6 text-sm text-lw-text-2")}>{message}</div>
}

function StalledIcon({ healing }: { healing: boolean }) {
  return healing
    ? <RefreshCw size={15} aria-hidden="true" className="shrink-0 text-lw-notice" />
    : <AlertTriangle size={15} aria-hidden="true" className="shrink-0 text-lw-error" />
}

function StalledRow({ item, now, off, expanded, onToggle }: { item: WorkItem; now: number; off: boolean; expanded: boolean; onToggle: () => void }) {
  const nudging = useNudge(item.task_id)
  const healing = item.stall?.healing
  return (
    <li className="border-t border-lw-line first:border-t-0">
      <div className={cn(rowLook, "border-t-0")}>
        <button
          type="button"
          aria-expanded={expanded}
          aria-label={`Inspect ${item.key}`}
          onClick={onToggle}
          className="hidden size-7 items-center justify-center rounded-md text-lw-text-2 transition-colors hover:bg-lw-selected hover:text-lw-text @xl:inline-flex"
        >
          <DisclosureIcon open={expanded} size={14} />
        </button>
        <StalledIcon healing={!!healing} />
        <div className="flex min-w-0 flex-[1_1_12rem] flex-col gap-0.5">
          <ItemTitle item={item} />
          <Why>{item.reason}</Why>
          {nudging.error && <p role="alert" className="m-0 text-xs text-lw-error">{nudging.error}</p>}
        </div>
        <div className="flex min-w-0 flex-wrap items-center justify-end gap-x-3 gap-y-1 text-xs text-lw-text-2">
          {itemLastKnown(item) && <LastKnown />}
          {healing && (
            <Chip tone="notice" icon={Info}>
              Legato · healing {healing.try}/{healing.of} at {clock(healing.next_at, now)}
            </Chip>
          )}
          <NudgeButton item={item} now={now} off={off} nudging={nudging} />
        </div>
      </div>
      {expanded && <RowInspectDrawer item={item} />}
    </li>
  )
}

export function StalledLane({ items, now, off }: { items: WorkItem[]; now: number; off: boolean }) {
  const fold = useFold(items, 15)
  const [expandedId, setExpandedId] = useState<string | null>(null)
  return (
    <section id="mission-stalled" aria-labelledby="mission-stalled-title" className="flex min-w-0 scroll-mt-4 flex-col gap-2">
      <h2 id="mission-stalled-title" className="sr-only">Stalled</h2>
      {items.length === 0 ? <EmptyTab message="Nothing is stalled." /> : (
        <div className={panel}>
          <ul id={fold.id} className="m-0 list-none p-0">
            {fold.shown.map((item) => (
              <StalledRow
                key={item.task_id}
                item={item}
                now={now}
                off={off}
                expanded={expandedId === item.task_id}
                onToggle={() => setExpandedId((cur) => cur === item.task_id ? null : item.task_id)}
              />
            ))}
          </ul>
          <More fold={fold.more} />
        </div>
      )}
    </section>
  )
}

const groupTone: Record<string, Tone> = { needs_you: "needs", stalled: "error", moving: "live", done: "done" }

function Group({ group }: { group: MissionGroup }) {
  const fold = useFold(group.rows, 15)
  const named = group.key && !group.label.includes(group.key)
  return (
    <li className="border-t border-lw-line first:border-t-0">
      <div className="flex flex-wrap items-baseline gap-x-2 gap-y-1 bg-lw-raised px-4 py-2.5 text-body-dense">
        <Chip tone={chipTone(groupTone[group.lane])}>{laneWords[group.lane] ?? "Others"}</Chip>
        <span className="min-w-0 break-words font-medium text-lw-text">{named && <span className="font-lw-mono text-xs">{group.key}: </span>}{group.label}</span>
        {group.unblocks > 0 && <span className="text-lw-text-2">unblocks {group.unblocks}</span>}
      </div>
      <ul id={fold.id} className="m-0 list-none p-0">
        {fold.shown.map(({ item, through }) => (
          <li key={item.task_id} className={cn("relative flex flex-col gap-0.5 border-t border-lw-line py-2.5 pr-4", through ? "pl-14" : "pl-8")}>
            <span aria-hidden="true" className={cn("absolute top-0 h-5 w-2 rounded-bl border-b border-l border-lw-line-strong", through ? "left-11" : "left-5")} />
            <div className="flex flex-wrap items-baseline justify-between gap-x-2">
              <ItemTitle item={item} />
              {itemLastKnown(item) && <LastKnown />}
            </div>
            <Why>{item.reason}</Why>
          </li>
        ))}
      </ul>
      <More fold={fold.more} />
      {group.also.length > 0 && <p className="m-0 border-t border-lw-line px-4 py-2 text-xs text-lw-text-2">
        Also frees {group.also.map((freed) => `${freed.key} (${laneWords[freed.lane] ?? freed.lane})`).join(", ")}
      </p>}
    </li>
  )
}

export function BlockedLane({ groups }: { groups: MissionGroup[] }) {
  return (
    <section id="mission-blocked" aria-labelledby="mission-blocked-title" className="flex min-w-0 scroll-mt-4 flex-col gap-2">
      <h2 id="mission-blocked-title" className="sr-only">Blocked</h2>
      {groups.length === 0 ? <EmptyTab message="Nothing is blocked." /> : (
        <ul className={panel}>{groups.map((group) => <Group key={group.id} group={group} />)}</ul>
      )}
    </section>
  )
}

function MovingRow({ item, now, expanded, onToggle }: { item: WorkItem; now: number; expanded: boolean; onToggle: () => void }) {
  const slow = item.slow && Date.parse(item.slow.at) <= now ? age(item.slow.since, now) : ""
  const last = age(item.last_progress_at, now)
  const detail = movingDetail(item)
  return (
    <li className="border-t border-lw-line first:border-t-0">
      <div className={cn(rowLook, "border-t-0")}>
        <button
          type="button"
          aria-expanded={expanded}
          aria-label={`Inspect ${item.key}`}
          onClick={onToggle}
          className="hidden size-7 items-center justify-center rounded-md text-lw-text-2 transition-colors hover:bg-lw-selected hover:text-lw-text @xl:inline-flex"
        >
          <DisclosureIcon open={expanded} size={14} />
        </button>
        <span aria-hidden="true" className={cn("size-2 shrink-0 rounded-full", item.state === "building" ? "bg-lw-live" : "bg-lw-done")} />
        <div className="flex min-w-0 flex-[1_1_12rem] flex-col gap-0.5">
          <ItemTitle item={item} />
          <Why>
            <span className="font-medium text-lw-text">{stateText(item)}</span>
            {detail && <span className="ml-2">{detail}</span>}
          </Why>
        </div>
        {itemLastKnown(item) && <LastKnown />}
        {slow
          ? <span className="shrink-0 font-lw-mono text-xs text-lw-needs tabular-nums">slow {slow}</span>
          : last && <span className="shrink-0 font-lw-mono text-xs text-lw-text-2 tabular-nums"><span className="sr-only">Last progress </span>{last}</span>}
      </div>
      {expanded && <RowInspectDrawer item={item} />}
    </li>
  )
}

export function MovingLane({ items, now }: { items: WorkItem[]; now: number }) {
  const fold = useFold(items, 15)
  const [expandedId, setExpandedId] = useState<string | null>(null)
  return (
    <section id="mission-moving" aria-labelledby="mission-moving-title" className="flex min-w-0 scroll-mt-4 flex-col gap-2">
      <h2 id="mission-moving-title" className="sr-only">Moving</h2>
      {items.length === 0 ? <EmptyTab message="Nothing is moving right now." /> : (
        <div className={panel}>
          <ul id={fold.id} className="m-0 list-none p-0">
            {fold.shown.map((item) => (
              <MovingRow
                key={item.task_id}
                item={item}
                now={now}
                expanded={expandedId === item.task_id}
                onToggle={() => setExpandedId((cur) => cur === item.task_id ? null : item.task_id)}
              />
            ))}
          </ul>
          <More fold={fold.more} />
        </div>
      )}
    </section>
  )
}

export function DoneLane({ items, now }: { items: WorkItem[]; now: number }) {
  const fold = useFold(items, 10)
  return (
    <section id="mission-done" aria-labelledby="mission-done-title" className="flex min-w-0 scroll-mt-4 flex-col gap-2">
      <h2 id="mission-done-title" className="sr-only">Done today</h2>
      {items.length === 0 ? <EmptyTab message="Nothing finished today yet." /> : (
        <div className={panel}>
          <ul id={fold.id} className="m-0 list-none p-0">
            {fold.shown.map((item) => (
              <li key={item.task_id} className="flex min-w-0 items-baseline gap-3 border-t border-lw-line px-4 py-2.5 first:border-t-0">
                <span className="shrink-0 font-lw-mono text-xs text-lw-text-2 tabular-nums">{clock(item.last_progress_at, now)}</span>
                <ItemTitle item={item} className="[&_a]:font-normal" />
              </li>
            ))}
          </ul>
          <More fold={fold.more} />
        </div>
      )}
    </section>
  )
}

// Parked is the cards in Doing or Review that nothing works on.
export function Parked({ count }: { count: number }) {
  if (!count) return null
  return (
    <Link to="/board" className="inline-flex items-center gap-1 text-xs text-lw-link no-underline hover:underline">
      <span>{count} {count === 1 ? "card" : "cards"} in Doing or Review with nothing running</span>
      <ChevronRight size={14} aria-hidden="true" className="shrink-0" />
    </Link>
  )
}
