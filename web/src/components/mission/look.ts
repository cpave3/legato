import { useId, useState } from "react"
import type { ChipTone } from "../ui/Chip"

export type Tone = "needs" | "error" | "live" | "done" | "plain"

const inks: Record<Tone, string> = { needs: "text-lw-needs", error: "text-lw-error", live: "text-lw-live", done: "text-lw-done", plain: "text-lw-text" }
export const ink = (tone: Tone) => inks[tone]

// chipTone is a tone's state chip: plain is idle.
const chipTones: Record<Tone, ChipTone> = { needs: "needs", error: "error", live: "live", done: "done", plain: "idle" }
export const chipTone = (tone: Tone = "plain") => chipTones[tone]

export const panel = "m-0 list-none overflow-hidden rounded-xl border border-lw-line bg-lw-surface p-0 shadow-[var(--shadow-lw-panel)]"

// useFold shows the first rows of a list past a limit, and the rest when
// asked for.
export function useFold<T>(rows: T[], limit = 8) {
  const id = useId()
  const [open, setOpen] = useState(false)
  const rest = rows.length - limit
  return {
    id,
    shown: open || rest <= 0 ? rows : rows.slice(0, limit),
    more: rest > 0 ? { id, open, rest, toggle: () => setOpen((was) => !was) } : null,
  }
}
