import type { LegatoClient } from "./legato"
import type { GlassesBridge } from "./glasses"
import type { Microphone } from "./microphone"
import type { State } from "./state"

// How long "Sent" stays up.
export const SENT_MS = 1500

// What the parts of a running app share. Everything that changes the state
// runs in turn in the queue, so a tap during a read waits for it rather than
// racing it.
export type App = {
  state: State
  bridge: GlassesBridge
  legato: LegatoClient
  microphone: Microphone
  // Draws the page the state shows now.
  show(): Promise<void>
  // Reads what is in front now, and shows it.
  refresh(): Promise<void>
  enqueue(work: () => Promise<void>): Promise<void>
}

// Runs work in the queue in a while.
export function later(app: Pick<App, "enqueue">, ms: number, work: () => Promise<void>): void {
  setTimeout(() => void app.enqueue(work), ms)
}
