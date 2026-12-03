import type { ReviewBrief, ReviewBriefItem, ReviewMessage } from "./review"

// Where each item of a review brief stands, for the brief page (LEG-778):
// it needs you (no outcome yet, or the agent answered your question), it
// waits on the agent, you settled it (acknowledged or flagged), it came
// over settled from an earlier revision (LEG-775), or it is resolved.

export type BriefItemState = "needs" | "answered" | "waiting" | "acknowledged" | "flagged" | "carried" | "resolved"

// One message of an item's thread: a question you asked or the agent's
// answer, oldest first.
export interface BriefThreadMessage {
  key: string
  author: "user" | "agent"
  body: string
  at: string
  // When the question reached the agent; absent while it waits to.
  deliveredAt?: string
}

// briefThread is an item's questions and answers: the brief's own, and a
// tour's from before briefs kept their own, in the order they were written.
export function briefThread(item: ReviewBriefItem, brief: ReviewBrief, tourMessages: ReviewMessage[] = []): BriefThreadMessage[] {
  const all: BriefThreadMessage[] = [
    ...tourMessages.filter((m) => m.brief_item_id === item.id)
      .map((m) => ({ key: `tour-${m.id}`, author: m.author === "user" ? "user" as const : "agent" as const, body: m.body, at: m.created_at, deliveredAt: m.delivered_at ?? undefined })),
    ...(brief.messages ?? []).filter((m) => m.brief_item_id === item.id)
      .map((m, i) => ({ key: `brief-${i}-${m.id}-${m.kind}`, author: m.author, body: m.body, at: m.created_at, deliveredAt: m.delivered_at ?? undefined })),
  ]
  return all.map((m, i) => ({ m, i })).sort((a, b) => a.m.at < b.m.at ? -1 : a.m.at > b.m.at ? 1 : a.i - b.i).map(({ m }) => m)
}

export function briefItemState(item: ReviewBriefItem, thread: BriefThreadMessage[]): BriefItemState {
  if (item.change === "resolved") return "resolved"
  if (item.carried_revision) return "carried"
  if (item.outcome === "acknowledged") return "acknowledged"
  if (item.outcome === "flagged") return "flagged"
  if (item.outcome === "asked") return thread.at(-1)?.author === "agent" ? "answered" : "waiting"
  return "needs"
}

export interface BriefEntry {
  item: ReviewBriefItem
  state: BriefItemState
  thread: BriefThreadMessage[]
}

export interface BriefModel {
  // Needs you: no outcome yet, or answered since you asked; in the brief's order.
  needs: BriefEntry[]
  waiting: BriefEntry[]
  settled: BriefEntry[]
  carried: BriefEntry[]
  resolved: BriefEntry[]
  // What is left to do, in the order the page shows it: needs, then waiting.
  open: BriefEntry[]
  counts: { need: number; waiting: number; settled: number }
}

export function briefModel(brief: ReviewBrief, tourMessages: ReviewMessage[] = []): BriefModel {
  const entries = brief.items.map((item) => {
    const thread = briefThread(item, brief, tourMessages)
    return { item, thread, state: briefItemState(item, thread) }
  })
  const of = (...states: BriefItemState[]) => entries.filter((e) => states.includes(e.state))
  const needs = of("needs", "answered")
  const waiting = of("waiting")
  const settled = of("acknowledged", "flagged")
  const carried = of("carried")
  return {
    needs, waiting, settled, carried, resolved: of("resolved"), open: [...needs, ...waiting],
    counts: { need: needs.length, waiting: waiting.length, settled: settled.length + carried.length },
  }
}

// clock is a time as the thread and the queue say it: the time of day
// today, else the day and the time.
export function clock(iso: string | undefined, now = new Date()): string {
  if (!iso) return ""
  const at = new Date(iso)
  if (Number.isNaN(at.getTime())) return ""
  const time = at.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit", hourCycle: "h23" })
  if (at.toDateString() === now.toDateString()) return time
  return `${at.toLocaleDateString(undefined, { day: "numeric", month: "short" })} ${time}`
}
