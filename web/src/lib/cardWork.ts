import { agoText, age, itemLastKnown, stateText } from "./mission"
import type { CardWork } from "./card-work-types"
import type { WorkItem } from "./workItems"

// The state of a work item as the surfaces beside Mission Control show it
// (LEG-746): the `work` of a card, a task, an agent and a run, in the words
// and tones of Mission Control. Nothing here says what state it is; a server
// that sends no work says nothing. See docs/ai/work-items.md § Elsewhere.

// The tones of Mission Control's lanes.
export type WorkTone = "needs" | "error" | "live" | "done" | "plain"

export type CardEdge = "needs" | "error" | ""

export interface WorkLook {
  glyph: string
  tone: WorkTone
  edge: CardEdge
}

const looks: Record<string, WorkLook> = {
  needs_you: { glyph: "◆", tone: "needs", edge: "needs" },
  stalled: { glyph: "⚠", tone: "error", edge: "error" },
  blocked: { glyph: "⊘", tone: "plain", edge: "" },
  moving: { glyph: "▸", tone: "live", edge: "" },
  done: { glyph: "✓", tone: "done", edge: "" },
}

// shownWork is work that shows: none for an item in no lane (done before
// today), and none from a server that sends none.
export function shownWork(work: CardWork | undefined): (CardWork & { lane: NonNullable<CardWork["lane"]> }) | null {
  return work?.lane ? { ...work, lane: work.lane } : null
}

// workLook is a lane's look, on every surface; one this client does not know
// is plain.
export function workLook(work: Pick<CardWork, "state" | "lane">): WorkLook {
  if (work.state === "stalled_healing") return { glyph: "↻", tone: "done", edge: "" }
  return looks[work.lane ?? ""] ?? { glyph: "·", tone: "plain", edge: "" }
}

// workWords is the state, and why; a reason that opens with the state is not
// told twice.
export function workWords(work: Pick<CardWork, "state" | "pass" | "reason">): { state: string; why: string } {
  const state = stateText(work)
  const reason = work.reason ?? ""
  return reason.startsWith(state) ? { state: reason, why: "" } : { state, why: reason }
}

// actedItem is the work as what acts on a decision takes its item.
export function actedItem(work: CardWork): WorkItem {
  return { ...work, lane: work.lane ?? "needs_you", rule: "", unblocks: { count: 0, items: [] } }
}

// workText is the state and why, in a line.
export function workText(work: Pick<CardWork, "state" | "pass" | "reason">): string {
  const { state, why } = workWords(work)
  return why ? `${state} · ${why}` : state
}

// workWhen says since when the operator can decide, else when the work last
// moved; and that it is last known while a source it rests on is behind.
export function workWhen(work: CardWork, now: number): { text: string; title: string } {
  const since = work.decision?.since ? age(work.decision.since, now) : ""
  const moved = work.last_progress_at ? agoText(work.last_progress_at, now) : ""
  const known = itemLastKnown(work) ? "last known" : ""
  return {
    text: [known, since || moved].filter(Boolean).join(" · "),
    title: [moved && `Last progress ${moved}`, `as of ${agoText(work.as_of, now)}`].filter(Boolean).join(" · "),
  }
}
