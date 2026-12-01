import type { AttentionAction, AttentionItem } from "./attention"
import { actedItem } from "./cardWork"
import { isDecision } from "./needsYou"
import type { WorkItem } from "./workItems"

// Attention's decisions of work items, and what any item offers.

export type StreamDecision = NonNullable<AttentionItem["decision"]>

// decisionOf is a decision with its work item, as the list has them; null for
// an item that is none, or whose work could not be read.
export function decisionOf(item: AttentionItem): { item: WorkItem; decision: StreamDecision } | null {
  if (!isDecision(item) || !item.decision || !item.work) return null
  return { item: { ...actedItem(item.work), title: item.title, decision: item.decision }, decision: item.decision }
}

// entryActions are an item's own. A decision is never dismissed: a question
// can be left without an answer, and one whose work could not be read is
// opened, not made.
export function entryActions(item: AttentionItem): AttentionAction[] {
  const actions = item.actions ?? []
  if (isDecision(item)) return actions.filter((action) => action.id === "open")
  return item.no_dismiss ? actions.map((action) => action.id === "dismiss" ? { ...action, label: "Don't answer" } : action) : actions
}
