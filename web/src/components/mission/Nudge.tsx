import { clock } from "../../lib/mission"
import type { WorkItem } from "../../lib/workItems"
import { Button } from "../ui/Button"
import type { useNudge } from "./useNudge"

export function NudgeButton({ item, now, off, nudging }: { item: WorkItem; now: number; off: boolean; nudging: ReturnType<typeof useNudge> }) {
  const nudge = item.stall?.nudge
  if (!nudge) return null
  // Not disabled, which would drop the keyboard's focus.
  const held = off || nudging.busy || !nudge.offered
  return (
    <>
      {!nudge.offered && <span>Nudged{nudge.again_at && `, again at ${clock(nudge.again_at, now)}`}</span>}
      <Button variant="outline" size="sm" data-keep={`act:${item.task_id}`} className="aria-disabled:cursor-not-allowed aria-disabled:opacity-50 max-md:min-h-11" title={nudge.label} aria-label={`Nudge ${item.key}: ${nudge.label}`}
        aria-disabled={held} aria-busy={nudging.busy} onClick={() => { if (!held) nudging.run() }}>{nudging.busy ? "Nudging" : "Nudge"}</Button>
    </>
  )
}
