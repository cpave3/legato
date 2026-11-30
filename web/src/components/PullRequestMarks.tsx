import type { ReactNode } from "react"
import { cn } from "../lib/utils"

export function Mark({ glyph, tone, children }: { glyph: string; tone: string; children: ReactNode }) {
  return <span className={cn("inline-flex items-center gap-1", tone)}><span aria-hidden="true">{glyph}</span><span>{children}</span></span>
}
