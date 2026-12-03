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
