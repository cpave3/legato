import { clock } from "../../../lib/mission"
import type { WorkItemView, WorkStage } from "../../../lib/workItem"
import { cn } from "../../../lib/utils"
import { ink, panel, type Tone } from "../look"
import { laneTone } from "./laneTone"

const bars: Record<Tone, string> = { needs: "border-lw-needs", error: "border-lw-error", live: "border-lw-live", done: "border-lw-done", plain: "border-lw-line-strong" }
type Look = { said: string; bar: string; ink: string }

// How a stage is drawn; the one an item is at, in its lane's colour.
function looksOf(tone: Tone): Record<WorkStage["status"], Look> {
  return {
    done: { said: "Done: ", bar: "border-lw-live", ink: "text-lw-text" },
    now: { said: "Now: ", bar: bars[tone], ink: ink(tone) },
    ahead: { said: "Ahead: ", bar: "border-dashed border-lw-line-strong", ink: "text-lw-text-2" },
  }
}

function Stage({ stage, look, now }: { stage: WorkStage; look: Look; now: number }) {
  return (
    <li aria-current={stage.status === "now" ? "step" : undefined} className={cn("min-w-0 @max-xl:border-l-[3px] @max-xl:pl-3 @xl:border-t-[3px] @xl:pt-2", look.bar)}>
      <div className={cn("break-words font-medium", look.ink)}><span className="sr-only">{look.said}</span>{stage.name}</div>
      <div className="break-words text-xs text-lw-text-2">{stage.detail}{stage.at && <>{stage.detail && " · "}<span className="whitespace-nowrap font-lw-mono">{clock(stage.at, now)}</span></>}</div>
    </li>
  )
}

// Lifecycle is where an item has been and what is ahead of it, with what
// each stage ahead waits on.
export function Lifecycle({ item, now }: { item: WorkItemView; now: number }) {
  if (!item.lifecycle?.length) return null
  const looks = looksOf(laneTone[item.lane] ?? "plain")
  return (
    <section aria-label="Lifecycle" className={cn(panel, "px-5 py-4 @max-xl:px-4")}>
      <ol className="m-0 grid list-none gap-1.5 p-0 @max-xl:gap-3 @xl:grid-flow-col @xl:auto-cols-fr">
        {item.lifecycle.map((stage, i) => <Stage key={`${stage.name}:${i}`} stage={stage} look={looks[stage.status]} now={now} />)}
      </ol>
    </section>
  )
}
