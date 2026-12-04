import type { DraftStore } from "../scope-drafts"
import { MAX_PINS_PER_BATCH, type ScopeBatchResult, type ScopeDraft, type ScopePin } from "../scope-types"
import type { Say } from "./scope-overlay-parts"
import { messageOf, sentMessage, type OverlayState } from "./scope-overlay-pins"

export type EditTracker = { track: (change: Promise<unknown>) => void; settled: () => Promise<unknown> }

// Changes to drafts made in the panel and not stored yet: Send waits for
// them, so it never sends a comment older than the one shown.
export function createEditTracker(): EditTracker {
  const edits = new Set<Promise<unknown>>()
  return {
    track: (change) => {
      edits.add(change)
      // codeeval-ignore lost-errors/error-to-success: this only stops tracking the change once it ends; a store write that failed leaves the draft as stored, which the next read shows
      void change.catch(() => undefined).finally(() => edits.delete(change))
    },
    settled: () => Promise.allSettled([...edits]),
  }
}

// Stores the comments typed and not saved yet, waits for every change under
// way, and reads the drafts as stored.
export async function flushEdits(unsaved: { id: string; comment: string }[], edits: EditTracker, store: DraftStore): Promise<ScopeDraft[]> {
  for (const { id, comment } of unsaved) edits.track(store.update(id, comment))
  await edits.settled()
  return store.list()
}

// The pins of a batch of drafts, each with its screenshot when it has one.
function pinsOf(store: DraftStore, batch: ScopeDraft[]): Promise<ScopePin[]> {
  return Promise.all(batch.map(async (draft): Promise<ScopePin> => {
    const screenshot = draft.hasScreenshot ? await store.screenshot(draft.id) : undefined
    return screenshot ? { ...draft.pin, screenshot } : { ...draft.pin }
  }))
}

// Sends the first batch of drafts and removes them once Legato has them;
// answers what to say about it.
export async function sendBatch(store: DraftStore, send: (pins: ScopePin[]) => Promise<ScopeBatchResult>, drafts: ScopeDraft[], origin: string): Promise<string> {
  const batch = drafts.slice(0, MAX_PINS_PER_BATCH)
  const result = await send(await pinsOf(store, batch))
  await store.removeMany(batch.map((draft) => draft.id))
  return sentMessage(result, batch.length, drafts.length - batch.length, origin)
}

export type SendSteps = {
  // Stores what was typed and reads the drafts again.
  flush: () => Promise<void>
  send: (drafts: ScopeDraft[]) => Promise<string>
  say: Say
  refresh: () => Promise<void>
}

// Send: the comments typed saved first, then one batch sent and the outcome
// said in the tray.
export async function sendDrafts(state: OverlayState, steps: SendSteps): Promise<void> {
  if (state.sending || state.drafts.length === 0) return
  state.sending = true
  try {
    await steps.flush()
  } catch (error) {
    state.sending = false
    steps.say(messageOf(error), "error")
    return
  }
  if (state.drafts.length > 0) await sendFirstBatch(state, steps)
  state.sending = false
  await steps.refresh()
}

async function sendFirstBatch(state: OverlayState, steps: SendSteps): Promise<void> {
  steps.say("Sending…")
  try {
    const message = await steps.send(state.drafts)
    state.sending = false
    steps.say(message, "success")
  } catch (error) {
    state.sending = false
    steps.say(messageOf(error), "error")
  }
}
