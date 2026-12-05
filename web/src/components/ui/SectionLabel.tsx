import type { ReactNode } from "react"

import { cn } from "../../lib/utils"

interface SectionLabelProps {
  // A heading by default; a plain label where the outline needs none.
  as?: "h2" | "h3" | "h4" | "p" | "span"
  id?: string
  children: ReactNode
  className?: string
}

// SectionLabel names a group of content in the label role and secondary
// ink, in sentence case (DESIGN.md § Components).
export function SectionLabel({ as: Element = "h2", id, children, className }: SectionLabelProps) {
  return <Element id={id} className={cn("m-0 text-xs font-medium text-lw-text-2", className)}>{children}</Element>
}
