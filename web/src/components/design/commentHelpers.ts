import type { KeyboardEvent } from "react"
import type { DesignComment } from "../../lib/design"

export function submitOnModEnter(event: KeyboardEvent<HTMLTextAreaElement>, submit: () => void) {
  if (event.key !== "Enter" || (!event.metaKey && !event.ctrlKey)) return
  event.preventDefault()
  submit()
}

/** Open first, then newest first: what still asks for the agent's work. */
export function orderComments(comments: DesignComment[]): DesignComment[] {
  return [...comments].sort((a, b) => Number(!!a.resolved_at) - Number(!!b.resolved_at) || b.created_at.localeCompare(a.created_at))
}
