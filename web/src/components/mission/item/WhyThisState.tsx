import { ChevronRight } from "lucide-react"
import { clock } from "../../../lib/mission"
import type { WorkItemView } from "../../../lib/workItem"
import { panel } from "../look"
import { Why } from "../parts"
import { cn } from "../../../lib/utils"

// WhyThisState is the rule that matched and the facts, as they were read for
// this page: one that changed since the item's as-of is not in its state yet.
export function WhyThisState({ item, now }: { item: WorkItemView; now: number }) {
  const { rule, text, facts } = item.why
  return (
    <details className={cn(panel, "group px-4")}>
      <summary data-keep="why" className="flex min-h-11 cursor-pointer list-none items-center gap-2 text-sm font-medium text-lw-text [&::-webkit-details-marker]:hidden">
        <ChevronRight size={16} aria-hidden="true" className="shrink-0 text-lw-text-2 group-open:rotate-90" />Why this state
      </summary>
      <div className="flex flex-col gap-2 pb-3.5">
        <p className="m-0 text-sm text-lw-text">{text ? `${text}.` : item.reason} <span className="font-lw-mono text-xs text-lw-text-2">{rule}</span></p>
        {item.reason && text && <Why>{item.reason}</Why>}
        {facts.length > 0 && <ul className="m-0 flex list-disc flex-col gap-1 pl-5 text-lw-text-2" aria-label="Its facts">
          {facts.map((fact, i) => <li key={`${i}:${fact.text}`}><Why>{fact.text}{fact.at && <span className="font-lw-mono text-xs"> · {clock(fact.at, now)}</span>}</Why></li>)}
        </ul>}
        {item.facts_read_at && <Why><span className="text-xs">Facts read at {clock(item.facts_read_at, now, true)}; the state is as of {clock(item.as_of, now, true)}.</span></Why>}
      </div>
    </details>
  )
}
