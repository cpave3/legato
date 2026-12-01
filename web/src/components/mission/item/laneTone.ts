import type { Tone } from "../look"

// laneTone is the colour of a lane's state; the rest are plain.
export const laneTone: Record<string, Tone> = { needs_you: "needs", stalled: "error", moving: "live", done: "done" }
