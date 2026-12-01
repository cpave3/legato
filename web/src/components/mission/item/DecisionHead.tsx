import { clock, knownAt } from "../../../lib/mission"
import { canPark } from "../../../lib/workActs"
import type { WorkItemView } from "../../../lib/workItem"
import { cn } from "../../../lib/utils"
import { Button } from "../../ui/Button"
import { ActSaid, DecisionAction } from "../act/DecisionAction"
import { useActs } from "../act/useActs"
import { panel } from "../look"
import { Chip, Why } from "../parts"

// DecisionHead is what the operator decides of an item: the sentence, the
// facts behind it and its choices as the engine gives them, one primary.

function Because({ item, now }: { item: WorkItemView; now: number }) {
  if (!item.because?.length) return null
  return (
    <ul className="m-0 flex list-none flex-col gap-0.5 p-0" aria-label="What it rests on">
      {item.because.map((line) => <li key={line.text}><Why>{line.text}{line.at && <span className="font-lw-mono text-xs"> · {clock(line.at, now)}</span>}</Why></li>)}
    </ul>
  )
}

function Also({ item, now }: { item: WorkItemView; now: number }) {
  if (!item.also?.length) return null
  return (
    <ul className="m-0 w-full list-none border-t border-lw-line p-0 pt-1" aria-label="Also yours to decide">
      {item.also.map((decision) => (
        <li key={decision.id} className="flex flex-wrap items-center gap-x-3 py-1.5">
          <div className="min-w-0 flex-[1_1_14rem]">
            <Why>{decision.reason}{decision.since && ` · since ${clock(decision.since, now)}`}</Why>
            <ActSaid item={item} decision={decision} />
          </div>
          {decision.last_known && <Chip>Last known</Chip>}
          <DecisionAction item={item} decision={decision} place="also" />
        </li>
      ))}
    </ul>
  )
}

export function ParkButton({ item, className }: { item: WorkItemView; className?: string }) {
  const acts = useActs()
  if (!canPark(item)) return null
  return <Button variant="ghost" data-keep="park" className={cn("min-h-11", className)} disabled={acts.off} onClick={() => acts.park(item)}>Park…</Button>
}

export function DecisionHead({ item, now }: { item: WorkItemView; now: number }) {
  const decision = item.decision
  if (!decision) return null
  return (
    <section aria-labelledby="mission-decision" className={cn(panel, "flex flex-wrap items-center gap-x-8 gap-y-4 px-5 py-[18px]", decision.last_known ? "border-dashed border-lw-line-strong" : "border-lw-needs/50")}>
      <div className="flex min-w-0 flex-[1_1_26rem] flex-col gap-1">
        <h2 id="mission-decision" className="m-0 break-words text-base font-semibold text-lw-text">{decision.reason || decision.verb}</h2>
        {decision.last_known && <Why>As last known at {clock(knownAt(item, item.sources), now)}.</Why>}
        <Because item={item} now={now} />
        <ActSaid item={item} decision={decision} />
      </div>
      <div className="flex flex-wrap gap-2.5 @max-xl:w-full"><DecisionAction item={item} decision={decision} place="head" /><ParkButton item={item} className="@max-xl:w-full" /></div>
      <Also item={item} now={now} />
    </section>
  )
}
