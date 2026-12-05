import type { LucideIcon } from "lucide-react"
import type { ReactNode } from "react"

import { cn } from "../../lib/utils"

interface EmptyStateProps {
  // A small line icon for the state.
  icon?: LucideIcon
  // The state, named: "No runs yet", "Nothing to review".
  title: string
  // At most one sentence, with a fact the reader needs.
  fact?: ReactNode
  // At most one action, its label a verb.
  action?: ReactNode
  // The heading's level in the page's outline.
  level?: 2 | 3
  className?: string
}

// EmptyState is what a list or a page shows when it has nothing (DESIGN.md §
// Voice & Content Strategy), centred in the space it is in. A list that
// failed to load is an error, never this.
export function EmptyState({ icon: Icon, title, fact, action, level = 2, className }: EmptyStateProps) {
  const Heading = level === 3 ? "h3" : "h2"
  return (
    <div className={cn("flex h-full min-h-40 w-full min-w-0 flex-1 flex-col items-center justify-center gap-2 p-6 text-center font-lw", className)}>
      {Icon && <Icon aria-hidden="true" size={20} strokeWidth={1.75} className="text-lw-text-2" />}
      <Heading className="m-0 text-sm font-semibold text-lw-text">{title}</Heading>
      {fact && <p className="m-0 max-w-[65ch] text-sm text-lw-text-2">{fact}</p>}
      {action && <div className="mt-2">{action}</div>}
    </div>
  )
}
