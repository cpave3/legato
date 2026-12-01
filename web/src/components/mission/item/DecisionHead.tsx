import { Link } from "react-router-dom"
import { checkLabel, clock, decisionHref, knownAt } from "../../../lib/mission"
import type { WorkItemView } from "../../../lib/workItem"
import type { WorkDecision } from "../../../lib/workItems"
import { cn } from "../../../lib/utils"
import { Button } from "../../ui/Button"
import { panel } from "../look"
import { Chip, Why } from "../parts"

// DecisionHead is what the operator decides of an item: the sentence, the
// facts behind it and its choices as the engine gives them, one primary.
// Each leads to where it is done; a declared wait is cleared here.

const clearId = (choice: string) => /^clear_condition:(\d+)$/.exec(choice)?.[1]

type Href = ReturnType<typeof decisionHref>

function Choice({ label, name, href, primary, off, onClear }: { label: string; name: string; href: Href; primary: boolean; off: boolean; onClear?: () => void }) {
  const look = { variant: primary ? "primary" as const : "outline" as const, className: "min-h-11 @max-xl:w-full", "data-keep": `choice:${label}` }
  if (onClear) return <Button {...look} disabled={off} onClick={onClear}>{label}</Button>
  if (off || !href) return <Button {...look} disabled>{label}</Button>
  return (
    <Button asChild {...look}>
      {"external" in href
        ? <a href={href.external} target="_blank" rel="noopener noreferrer" aria-label={`${name}, in a new tab`} className="no-underline">{label}</a>
        : <Link to={href.path} className="no-underline">{label}</Link>}
    </Button>
  )
}

function Choices({ item, decision, off, onClear }: { item: WorkItemView; decision: WorkDecision; off: boolean; onClear: (conditionId: number) => void }) {
  const href = decisionHref(item, decision)
  if (decision.last_known) return <Choice label={checkLabel({ ...item, decision })} name="Check" href={href} primary={false} off={off} />
  const choices = decision.choices?.length ? decision.choices : [{ id: decision.id, label: decision.verb }]
  return choices.map((choice, i) => {
    const condition = clearId(choice.id)
    return <Choice key={choice.id} label={choice.label} name={choice.label} href={href} primary={i === 0} off={off} onClear={condition ? () => onClear(Number(condition)) : undefined} />
  })
}

function Because({ item, now }: { item: WorkItemView; now: number }) {
  if (!item.because?.length) return null
  return (
    <ul className="m-0 flex list-none flex-col gap-0.5 p-0" aria-label="What it rests on">
      {item.because.map((line) => <li key={line.text}><Why>{line.text}{line.at && <span className="font-lw-mono text-xs"> · {clock(line.at, now)}</span>}</Why></li>)}
    </ul>
  )
}

function Also({ item, off, now }: { item: WorkItemView; off: boolean; now: number }) {
  if (!item.also?.length) return null
  return (
    <ul className="m-0 w-full list-none border-t border-lw-line p-0 pt-1" aria-label="Also yours to decide">
      {item.also.map((decision) => {
        const href = decisionHref(item, decision)
        return (
          <li key={decision.id} className="flex flex-wrap items-center gap-x-3 py-1.5">
            <div className="min-w-0 flex-[1_1_14rem]"><Why>{decision.reason}{decision.since && ` · since ${clock(decision.since, now)}`}</Why></div>
            {decision.last_known && <Chip>Last known</Chip>}
            <Choice label={decision.last_known ? checkLabel({ ...item, decision }) : decision.verb} name={decision.verb} href={href} primary={false} off={off} />
          </li>
        )
      })}
    </ul>
  )
}

export function DecisionHead({ item, off, now, onClear }: { item: WorkItemView; off: boolean; now: number; onClear: (conditionId: number) => void }) {
  const decision = item.decision
  if (!decision) return null
  return (
    <section aria-labelledby="mission-decision" className={cn(panel, "flex flex-wrap items-center gap-x-8 gap-y-4 px-5 py-[18px]", decision.last_known ? "border-dashed border-lw-line-strong" : "border-lw-needs/50")}>
      <div className="flex min-w-0 flex-[1_1_26rem] flex-col gap-1">
        <h2 id="mission-decision" className="m-0 break-words text-base font-semibold text-lw-text">{decision.reason || decision.verb}</h2>
        {decision.last_known && <Why>As last known at {clock(knownAt(item, item.sources), now)}.</Why>}
        <Because item={item} now={now} />
      </div>
      <div className="flex flex-wrap gap-2.5 @max-xl:w-full"><Choices item={item} decision={decision} off={off} onClear={onClear} /></div>
      <Also item={item} off={off} now={now} />
    </section>
  )
}
