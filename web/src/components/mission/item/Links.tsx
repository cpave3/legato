import { clock, laneWords } from "../../../lib/mission"
import { hasLinks, type WorkItemView } from "../../../lib/workItem"
import type { WorkCondition, WorkUnblocked } from "../../../lib/workItems"
import { Button } from "../../ui/Button"
import { Chip } from "../../ui/Chip"
import { Why } from "../parts"
import { CardLink, MainSection, Row, Rows } from "./parts"

const declarers: Record<string, string> = { operator: "you", agent: "an agent", steward: "the steward", reeve: "the Reeve" }

// What says that an item waits, in a word.
const sources: Record<string, string> = { stack: "stack base", ticket: "its ticket", shared_loop: "same review loop", merge: "whose merge it is", review: "a required review", wait: "what it waits on" }

function whoSays(condition: WorkCondition): string {
  if (condition.id) return `declared by ${declarers[condition.source ?? ""] ?? condition.declared_by}`
  return sources[condition.source ?? ""] ?? (condition.source ?? "").replaceAll("_", " ")
}

type Act = { off: boolean; onAdd?: () => void; onClear: (conditionId: number) => void }

// What it waits for: the card's key in it opens that card's page, or comes
// before it.
function Target({ condition, label }: { condition: WorkCondition; label: string }) {
  const of = condition.of
  if (!of) return label
  const link = <CardLink taskId={of.task_id} card={of} />
  const at = label.indexOf(of.key)
  if (at < 0) return <>{link} {label}</>
  return <>{label.slice(0, at)}{link}{label.slice(at + of.key.length)}</>
}

function WaitRow({ condition, off, onClear }: { condition: WorkCondition } & Pick<Act, "off" | "onClear">) {
  const label = condition.label || condition.target
  return (
    <Row className="grid grid-cols-[5.75rem_minmax(0,1fr)_auto] items-center">
      <span className="text-lw-text-2">{condition.source === "stack" ? "Merges after" : "Waits for"}</span>
      <div className="min-w-0">
        <span className="break-words"><Target condition={condition} label={label} /></span>
        <Why>{[whoSays(condition), condition.reason, condition.last_known ? "as last known" : ""].filter(Boolean).join(" · ")}</Why>
      </div>
      {condition.id && <Button variant="outline" size="sm" className="max-md:min-h-11" data-keep={`clear:${condition.id}`} disabled={off} aria-label={`Clear the wait for ${label}`} onClick={() => onClear(condition.id!)}>Clear</Button>}
    </Row>
  )
}

function FreesRow({ freed }: { freed: WorkUnblocked }) {
  return (
    <Row className="grid grid-cols-[5.75rem_minmax(0,1fr)_auto] items-baseline">
      <span className="text-lw-text-2">Frees</span>
      <span className="min-w-0 break-words"><CardLink taskId={freed.task_id} card={freed} /> {freed.title}{!freed.direct && <span className="text-xs text-lw-text-2"> · through others</span>}</span>
      <Chip tone="idle">{laneWords[freed.lane] ?? freed.lane}</Chip>
    </Row>
  )
}

// Links are what an item frees and what it waits for, with the declared
// waits, which can be cleared, and one more declared.
export function Links({ item, off, onAdd, onClear, now }: { item: WorkItemView; now: number } & Act) {
  if (!hasLinks(item)) return null
  const worker = item.worker
  return (
    <MainSection id="links" title="Links" aside={worker && <>as {worker.name} says{worker.as_of && ` at ${clock(worker.as_of, now)}`}</>}>
      <Rows rows={item.unblocks.items} render={(freed) => <FreesRow key={freed.task_id} freed={freed} />} />
      {!!item.conditions?.length && <div className={item.unblocks.items.length ? "border-t border-lw-line" : ""}>
        <Rows rows={item.conditions} render={(condition) => <WaitRow key={`${condition.predicate}:${condition.target}:${condition.on ?? ""}`} condition={condition} off={off} onClear={onClear} />} />
      </div>}
      {onAdd && <div className="border-t border-lw-line px-4 py-2"><AddWait off={off} onAdd={onAdd} /></div>}
    </MainSection>
  )
}

export function AddWait({ off, onAdd }: { off: boolean; onAdd: () => void }) {
  return <Button variant="outline" size="sm" className="max-md:min-h-11" data-keep="add-wait" disabled={off} onClick={onAdd}>Add a wait</Button>
}
