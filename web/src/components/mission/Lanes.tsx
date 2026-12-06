import { Link } from "react-router-dom"
import { AlertTriangle, ChevronRight, RefreshCw } from "lucide-react"
import { age, clock, itemLastKnown, laneWords, stateText, type MissionGroup } from "../../lib/mission"
import type { WorkItem } from "../../lib/workItems"
import { cn } from "../../lib/utils"
import { NudgeButton } from "./Nudge"
import { useNudge } from "./useNudge"
import { Chip } from "../ui/Chip"
import { chipTone, panel, useFold, type Tone } from "./look"
import { ItemTitle, LastKnown, More, Section, Why } from "./parts"

const rowLook = "flex flex-wrap items-center gap-x-3.5 gap-y-2 border-t border-lw-line px-4 py-3 first:border-t-0"

function StalledIcon({ healing }: { healing: boolean }) {
  return healing
    ? <RefreshCw size={16} aria-hidden="true" className="shrink-0 text-lw-done" />
    : <AlertTriangle size={16} aria-hidden="true" className="shrink-0 text-lw-error" />
}

function StalledRow({ item, now, off }: { item: WorkItem; now: number; off: boolean }) {
  const nudging = useNudge(item.task_id)
  const healing = item.stall?.healing
  return (
    <li className={rowLook}>
      <StalledIcon healing={!!healing} />
      <div className="flex min-w-0 flex-[1_1_12rem] flex-col gap-0.5">
        <ItemTitle item={item} />
        <Why>{item.reason}</Why>
        {nudging.error && <p role="alert" className="m-0 text-xs text-lw-error">{nudging.error}</p>}
      </div>
      <div className="flex min-w-0 flex-wrap items-center justify-end gap-x-3 gap-y-1 text-xs text-lw-text-2">
        {itemLastKnown(item) && <LastKnown />}
        <Chip tone={healing ? "done" : "error"}>{stateText(item)}</Chip>
        {healing && <span>try {healing.try} of {healing.of} at {clock(healing.next_at, now)}</span>}
        <NudgeButton item={item} now={now} off={off} nudging={nudging} />
      </div>
    </li>
  )
}

export function StalledLane({ items, now, off }: { items: WorkItem[]; now: number; off: boolean }) {
  const fold = useFold(items)
  if (!items.length) return null
  return (
    <Section id="mission-stalled" title="Stalled" tone="error">
      <div className={panel}>
        <ul id={fold.id} className="m-0 list-none p-0">{fold.shown.map((item) => <StalledRow key={item.task_id} item={item} now={now} off={off} />)}</ul>
        <More fold={fold.more} />
      </div>
    </Section>
  )
}

const groupTone: Record<string, Tone> = { needs_you: "needs", stalled: "error", moving: "live", done: "done" }

function Group({ group }: { group: MissionGroup }) {
  const fold = useFold(group.rows)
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
  if (!groups.length) return null
  return (
    <Section id="mission-blocked" title="Blocked">
      <ul className={panel}>{groups.map((group) => <Group key={group.id} group={group} />)}</ul>
    </Section>
  )
}

function MovingRow({ item, now }: { item: WorkItem; now: number }) {
  const slow = item.slow && Date.parse(item.slow.at) <= now ? age(item.slow.since, now) : ""
  const last = age(item.last_progress_at, now)
  return (
    <li className={rowLook}>
      <span aria-hidden="true" className={cn("size-2 shrink-0 rounded-full", item.state === "building" ? "bg-lw-live" : "bg-lw-done")} />
      <div className="flex min-w-0 flex-[1_1_12rem] flex-col gap-0.5">
        <ItemTitle item={item} />
        <Why><span className="text-lw-text">{stateText(item)}</span>{item.reason && ` · ${item.reason}`}</Why>
      </div>
      {itemLastKnown(item) && <LastKnown />}
      {slow
        ? <span className="shrink-0 font-lw-mono text-xs text-lw-needs">slow {slow}</span>
        : last && <span className="shrink-0 font-lw-mono text-xs text-lw-text-2"><span className="sr-only">Last progress </span>{last}</span>}
    </li>
  )
}

export function MovingLane({ items, now }: { items: WorkItem[]; now: number }) {
  const fold = useFold(items)
  if (!items.length) return null
  return (
    <Section id="mission-moving" title="Moving" tone="live">
      <div className={panel}>
        <ul id={fold.id} className="m-0 list-none p-0">{fold.shown.map((item) => <MovingRow key={item.task_id} item={item} now={now} />)}</ul>
        <More fold={fold.more} />
      </div>
    </Section>
  )
}

export function DoneLane({ items, now }: { items: WorkItem[]; now: number }) {
  const fold = useFold(items, 5)
  if (!items.length) return null
  return (
    <Section id="mission-done" title="Done today" tone="done">
      <div className={panel}>
        <ul id={fold.id} className="m-0 list-none px-4 py-2">
          {fold.shown.map((item) => (
            <li key={item.task_id} className="flex min-w-0 items-baseline gap-2.5 py-1">
              <span className="shrink-0 font-lw-mono text-xs text-lw-text-2">{clock(item.last_progress_at, now)}</span>
              <ItemTitle item={item} className="[&_a]:font-normal" />
            </li>
          ))}
        </ul>
        <More fold={fold.more} />
      </div>
    </Section>
  )
}

// Parked is the cards in Doing or Review that nothing works on: a row of the
// lanes' layout that opens the board.
export function Parked({ count }: { count: number }) {
  if (!count) return null
  return (
    <Link to="/board" className={cn(panel, "flex min-h-11 items-center gap-2 px-4 py-2.5 text-body-dense text-lw-text no-underline hover:bg-lw-raised")}>
      <span className="min-w-0 flex-1">{count} {count === 1 ? "card" : "cards"} in Doing or Review with nothing running</span>
      <ChevronRight size={16} aria-hidden="true" className="shrink-0 text-lw-text-2" />
    </Link>
  )
}
