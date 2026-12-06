import { Link } from "react-router-dom"
import { cardPath, clock, missionPath } from "../../../lib/mission"
import type { WorkItemView } from "../../../lib/workItem"
import { cn } from "../../../lib/utils"
import { NudgeButton } from "../Nudge"
import { panel } from "../look"
import { Why } from "../parts"
import { useNudge } from "../useNudge"
import { ParkButton } from "./DecisionHead"
import { laneTone } from "./laneTone"

const sentences: Record<string, string> = {
  done: "This work is done.", parked: "Nothing of this work is running.", blocked: "Nothing of this work can go on yet.",
  stalled_nudge: "This work stopped moving.", stalled_healing: "This work stopped moving. Legato is trying to move it.",
}

const borders: Record<string, string> = { error: "border-lw-error/50", live: "border-lw-live/40", done: "border-lw-done/40" }

function Healing({ item, now }: { item: WorkItemView; now: number }) {
  const healing = item.stall?.healing
  if (!healing) return null
  return <span className="text-body-dense text-lw-text-2">Try {healing.try} of {healing.of} at {clock(healing.next_at, now)}</span>
}

// StateHead is where an item stands that has nothing for the operator to
// decide, with the one thing to do about it.
export function StateHead({ item, off, now }: { item: WorkItemView; off: boolean; now: number }) {
  const nudging = useNudge(item.task_id)
  const tone = laneTone[item.lane] ?? "plain"
  const waits = (item.conditions ?? []).filter((condition) => condition.of && condition.of.task_id !== item.task_id)
  const of = [...new Map(waits.map((condition) => [condition.of!.task_id, condition.of!])).values()]
  const rests = !item.lane || item.state === "done"
  return (
    <section aria-label="Where it stands" className={cn(panel, "flex flex-wrap items-center gap-x-6 gap-y-3 px-5 py-4", borders[tone])}>
      <div className="flex min-w-0 flex-[1_1_20rem] flex-col gap-1">
        <p className="m-0 break-words text-base font-semibold text-lw-text">{sentences[item.state] ?? item.reason}</p>
        {sentences[item.state] && <Why>{item.reason}</Why>}
        {nudging.error && <p role="alert" className="m-0 text-xs text-lw-error">{nudging.error}</p>}
      </div>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2 text-xs text-lw-text-2">
        <Healing item={item} now={now} />
        <NudgeButton item={item} now={now} off={off} nudging={nudging} />
        {of.map((card) => <Link key={card.task_id} to={missionPath(card.task_id)} className={link}>Open {card.key}</Link>)}
        <ParkButton item={item} />
        {rests && <Link to={cardPath(item.task_id)} className={link}>Open card</Link>}
      </div>
    </section>
  )
}

const link = "inline-flex min-h-11 items-center text-body-dense text-lw-link underline-offset-2 hover:underline"
