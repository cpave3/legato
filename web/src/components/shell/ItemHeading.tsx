import { ArrowLeft } from "lucide-react"
import { isValidElement, type ReactNode } from "react"
import { Link } from "react-router-dom"

import { cn } from "../../lib/utils"

interface ItemHeadingProps {
  // The list the item belongs to, or a breadcrumb of one's own.
  back: { to: string; label: string } | ReactNode
  title: ReactNode
  // The item's facts: its key, kind, state, revision.
  meta?: ReactNode
  // Anything else the band carries under the facts: pull requests.
  children?: ReactNode
  className?: string
}

// ItemHeading is the band an item's page puts under its h1 (DESIGN.md §
// Layout): a back link to the list, the item's name as an h2, its facts.
// It goes in PageHeader's tabs slot, before the page's view tabs.
export function ItemHeading({ back, title, meta, children, className }: ItemHeadingProps) {
  const link = back && !isValidElement(back) && typeof back === "object" && "to" in back
    ? <Link to={back.to} className="inline-flex min-h-6 items-center gap-1 text-xs text-lw-text-2 hover:text-lw-text"><ArrowLeft size={14} aria-hidden="true" />{back.label}</Link>
    : back as ReactNode
  return <div data-item-heading className={cn("min-w-0 pb-3", className)}>
    {link}
    <h2 className="m-0 mt-1 break-words text-base font-semibold text-lw-text">{title}</h2>
    {meta && <div className="mt-1 flex flex-wrap items-center gap-2 text-xs text-lw-text-2">{meta}</div>}
    {children}
  </div>
}
