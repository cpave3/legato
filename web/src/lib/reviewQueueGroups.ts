import type { ReviewQueueItem } from "./review"

// The review queue's groups (LEG-778), the brief page's words: Needs you
// (brief items with no outcome or a new answer, or a tour's steps to
// review), Waiting on the agent (only questions the agent has not
// answered), Nothing needs you, and tours still being written. The server
// orders the entries; each group keeps that order.

export type QueueGroup = "needs" | "waiting" | "nothing" | "capturing"

export function queueGroup(item: ReviewQueueItem): QueueGroup {
  if (item.status === "capturing") return "capturing"
  const need = item.brief_need ?? item.brief_count ?? 0
  if (need + (item.brief_answered ?? 0) > 0) return "needs"
  if (item.kind !== "brief" && item.unreviewed > 0) return "needs"
  if ((item.brief_waiting ?? 0) > 0) return "waiting"
  return "nothing"
}

export type QueueGroups = Record<QueueGroup, ReviewQueueItem[]>

export function queueGroups(items: ReviewQueueItem[]): QueueGroups {
  const groups: QueueGroups = { needs: [], waiting: [], nothing: [], capturing: [] }
  for (const item of items) groups[queueGroup(item)].push(item)
  return groups
}

export const isBriefEntry = (item: ReviewQueueItem) => item.kind === "brief"
export const entryLabel = (item: ReviewQueueItem) => item.name || item.title || item.task_id

// removalPlan is what removing the selected entries does: tours are
// deleted, briefs leave the queue, and briefs their loop waits on stay.
export function removalPlan(selected: ReviewQueueItem[]) {
  const tours = selected.filter((item) => !isBriefEntry(item))
  const briefs = selected.filter((item) => isBriefEntry(item) && !item.held)
  const held = selected.filter((item) => isBriefEntry(item) && item.held)
  return { tours, briefs, held, going: tours.length + briefs.length }
}

export type RemovalPlan = ReturnType<typeof removalPlan>

// ago is how long ago an entry became ready, in the queue's words.
export function ago(iso: string): string {
  const at = new Date(iso.includes("T") ? iso : `${iso.replace(" ", "T")}Z`).getTime()
  if (Number.isNaN(at)) return ""
  const mins = Math.floor((Date.now() - at) / 60000)
  if (mins < 1) return "just now"
  if (mins < 60) return `${mins}m ago`
  const hours = Math.floor(mins / 60)
  if (hours < 24) return `${hours}h ago`
  const days = Math.floor(hours / 24)
  return days === 1 ? "yesterday" : `${days} days ago`
}
