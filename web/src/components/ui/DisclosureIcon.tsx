import { ChevronDown, ChevronRight } from "lucide-react"

import { cn } from "../../lib/utils"

// DisclosureIcon is the arrow of a row that opens: right while shut, down
// while open (DESIGN.md § Components: Disclosure). The button it sits in
// says the same with aria-expanded, so the icon is hidden from readers.
export function DisclosureIcon({ open, className }: { open: boolean; className?: string }) {
  const Icon = open ? ChevronDown : ChevronRight
  return <Icon aria-hidden="true" size={14} strokeWidth={1.75} className={cn("shrink-0 text-lw-text-2", className)} />
}
