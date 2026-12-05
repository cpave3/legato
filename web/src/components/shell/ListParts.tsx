import type { ReactNode } from "react"
import { Link } from "react-router-dom"

import { cn } from "../../lib/utils"

// The parts a list page draws its groups and rows with (DESIGN.md § Page
// archetypes, List).

interface ListSectionProps {
  title: string
  // How many the group holds, beside its heading.
  count?: number
  // A short note at the right of the heading, from md: how it is ordered.
  aside?: ReactNode
  // needs-attention colours the count of a group that waits for you.
  tone?: "needs"
  // What the group says when it holds nothing; without it, an empty group
  // is not drawn, unless it has a heading of its own (a fold).
  empty?: ReactNode
  // The heading, a button that folds the group, in place of the title.
  heading?: ReactNode
  children?: ReactNode
  className?: string
}

// ListSection is one group of a list: a region named for it, its heading in
// the section-title role with its count, and its rows.
export function ListSection({ title, count, aside, tone, empty, heading, children, className }: ListSectionProps) {
  const has = Array.isArray(children) ? children.length > 0 : Boolean(children)
  if (!has && empty === undefined && !heading) return null
  return <section aria-label={title} className={cn("flex flex-col gap-2", className)}>
    <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
      {heading ?? <h2 className="m-0 text-base font-semibold text-lw-text">{title}{count !== undefined && <span className={cn("ml-2 text-sm font-normal tabular-nums", tone === "needs" && count > 0 ? "text-lw-needs" : "text-lw-text-2")}>{count}</span>}</h2>}
      {aside && <span className="hidden text-xs text-lw-text-2 md:inline">{aside}</span>}
    </div>
    {has ? children : empty != null && <EmptyLine>{empty}</EmptyLine>}
  </section>
}

// EmptyLine is what a group, or a filtered list, says when it holds
// nothing: one quiet sentence. A whole page with nothing uses EmptyState.
export function EmptyLine({ children, className }: { children: ReactNode; className?: string }) {
  return <p className={cn("m-0 text-sm text-lw-text-2", className)}>{children}</p>
}

interface ListRowsProps {
  label: string
  // A group that waits for you edges its panel in needs-attention.
  tone?: "needs"
  children: ReactNode
  className?: string
}

// ListRows is a group's rows on one panel, divided by rules.
export function ListRows({ label, tone, children, className }: ListRowsProps) {
  return <ul aria-label={label} className={cn("m-0 list-none overflow-hidden rounded-xl border bg-lw-surface p-0", tone === "needs" ? "border-lw-needs/40" : "border-lw-line", className)}>{children}</ul>
}

interface ListRowProps {
  // The item's page; a row without one opens nothing.
  to?: string
  // Before the text: a thumbnail, a state.
  leading?: ReactNode
  title: ReactNode
  // The facts above the title: kind, key, state, revision, when.
  meta?: ReactNode
  // A sentence under the title.
  summary?: ReactNode
  // At the right, inside the link: what needs you, when, an arrow.
  trailing?: ReactNode
  // At the right, outside the link: the row's own actions.
  actions?: ReactNode
  // Under the row, outside the link: a gate that waits on it, its task.
  footer?: ReactNode
  focused?: boolean
  // The row is picked (a selection, a confirmation).
  selected?: boolean
  className?: string
  label?: string
}

// ListRow is one item of a list: its facts, its title (an h3) and a line
// about it, the whole of it a link to the item's page, with the row's own
// actions beside the link and anything about the item under it.
export function ListRow({ to, leading, title, meta, summary, trailing, actions, footer, focused, selected, className, label }: ListRowProps) {
  const body = <>
    {leading && <div className="shrink-0">{leading}</div>}
    <div className="min-w-0 flex-1">
      {meta && <div className="flex flex-wrap items-center gap-2 text-xs text-lw-text-2">{meta}</div>}
      <h3 className={cn("m-0 break-words text-sm font-semibold text-lw-text", meta && "mt-1.5")}>{title}</h3>
      {summary && <p className="m-0 mt-1 line-clamp-2 text-sm text-lw-text-2">{summary}</p>}
    </div>
    {trailing && <div className="flex shrink-0 items-center gap-3 text-xs text-lw-text-2">{trailing}</div>}
  </>
  const inner = "flex min-w-0 flex-1 items-start gap-3 px-4 py-3"
  return <li aria-label={label} data-focused={focused ? "true" : undefined}
    className={cn("border-t border-lw-line first:border-t-0", focused && "bg-lw-selected", selected && "bg-lw-raised", className)}>
    <div className="flex flex-wrap items-start sm:flex-nowrap">
      {to ? <Link to={to} className={cn(inner, "transition-colors hover:bg-lw-raised")}>{body}</Link> : <div className={inner}>{body}</div>}
      {actions && <div className="flex shrink-0 flex-wrap items-center gap-1.5 px-4 pb-3 sm:py-3 sm:pl-0">{actions}</div>}
    </div>
    {footer}
  </li>
}
