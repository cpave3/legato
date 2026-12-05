import { Check, Flag, MessageSquare } from "lucide-react"
import { Kbd, SeverityDot } from "./parts"
import type { BriefEntry, BriefModel } from "../../lib/briefItems"
import { cn } from "../../lib/utils"

// The index beside the items on a wide screen: every item by group, the
// focused one marked; a click jumps to it.

function Marker({ entry }: { entry: BriefEntry }) {
  switch (entry.state) {
    case "needs": return <SeverityDot severity={entry.item.severity} className="mt-1.5" />
    case "answered": return <MessageSquare aria-hidden size={12} className="mt-1 shrink-0 text-lw-needs" />
    case "waiting": return <span aria-hidden className="mt-1.5 size-2 shrink-0 rounded-full bg-lw-live" />
    case "flagged": return <Flag aria-hidden size={12} className="mt-1 shrink-0 text-lw-needs" />
    default: return <Check aria-hidden size={12} className="mt-1 shrink-0 text-lw-done" />
  }
}

type Props = { model: BriefModel; focused: string | null; onJump: (itemId: string) => void; keys: boolean }

export function BriefIndex({ model, focused, onJump, keys }: Props) {
  const groups: [string, BriefEntry[]][] = [
    ["Needs you", model.needs], ["Waiting on the agent", model.waiting], ["Settled", model.settled], ["Already resolved", model.carried],
  ]
  return (
    <nav aria-label="Items" className="sticky top-0 hidden max-h-full w-[272px] shrink-0 self-start overflow-y-auto pb-6 min-[1100px]:block">
      {groups.filter(([, entries]) => entries.length > 0).map(([title, entries]) => (
        <div key={title} className="mb-4">
          <h3 className="px-2.5 pb-1.5 text-xs text-lw-text-2">{title}</h3>
          <ul>
            {entries.map((entry) => (
              <li key={entry.item.id}>
                <button type="button" onClick={() => onJump(entry.item.id)} aria-current={focused === entry.item.id ? "true" : undefined}
                  className={cn("flex w-full items-start gap-2.5 rounded-md px-2.5 py-1.5 text-left text-sm hover:bg-lw-surface",
                    focused === entry.item.id ? "bg-lw-raised text-lw-text" : entry.state === "needs" || entry.state === "answered" || entry.state === "waiting" ? "text-lw-text" : "text-lw-text-2")}>
                  <Marker entry={entry} />
                  <span className="line-clamp-2 min-w-0">{entry.item.title.replace(/`/g, "")}</span>
                </button>
              </li>
            ))}
          </ul>
        </div>
      ))}
      {keys && (
        <p className="flex flex-wrap items-center gap-x-3 gap-y-1 px-2.5 text-xs text-lw-text-2">
          <span className="inline-flex items-center gap-1"><Kbd>J</Kbd><Kbd>K</Kbd> move</span>
          <span className="inline-flex items-center gap-1"><Kbd>A</Kbd> acknowledge</span>
          <span className="inline-flex items-center gap-1"><Kbd>Q</Kbd> ask</span>
          <span className="inline-flex items-center gap-1"><Kbd>F</Kbd> flag</span>
        </p>
      )}
    </nav>
  )
}
