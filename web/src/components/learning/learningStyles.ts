import type { ChipTone } from "../ui/Chip"
import { fieldFocus } from "../ui/fieldFocus"

// The Learning pages' fields (DESIGN.md § Components, Inputs): the canvas
// fill, the boundary edge, the focus ring in the focus role.
export const learningInputClass = `min-h-11 rounded-md border border-lw-line-strong bg-lw-ground px-3 text-sm text-lw-text placeholder:text-lw-faint sm:min-h-9 ${fieldFocus}`

// statusTone is a learning's status as a state: what waits for a decision
// needs you, what is accepted is done, what was turned away or went stale
// is idle.
export function statusTone(status: string): ChipTone {
  switch (status) {
    case "candidate":
    case "action_proposed":
      return "needs"
    case "validated":
    case "incorporated":
      return "done"
    case "rejected":
    case "stale":
      return "idle"
    default:
      return "neutral"
  }
}
