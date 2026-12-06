import type { LucideIcon } from "lucide-react"
import type { ReactNode } from "react"

import { cn } from "../../lib/utils"

// neutral is a kind of thing ("Plan", "Design"); notice is Legato speaking
// (the label of its event rows in a conversation, DESIGN.md § Legato's
// messages); the others are the operational states: running (live), needs
// attention (needs), complete (done), error and idle.
export type ChipTone = "neutral" | "notice" | "live" | "needs" | "done" | "error" | "idle"

const tones: Record<ChipTone, string> = {
  neutral: "bg-lw-raised px-1.5 text-lw-text-2",
  notice: "bg-lw-notice-soft px-1.5 text-lw-notice ring-1 ring-inset ring-lw-notice-line",
  live: "bg-lw-live-soft px-2 text-lw-live",
  needs: "bg-lw-needs-soft px-2 text-lw-needs",
  done: "bg-lw-done-soft px-2 text-lw-done",
  error: "bg-lw-error-soft px-2 text-lw-error",
  idle: "bg-lw-idle-soft px-2 text-lw-text-2",
}

interface ChipProps {
  tone?: ChipTone
  // A state's icon, beside the word that names it.
  icon?: LucideIcon
  children: ReactNode
  className?: string
}

// Chip is a short label in the label role (DESIGN.md § Components). A state
// chip is its wash and ink with a word, and an icon when given: never hue
// alone.
export function Chip({ tone = "neutral", icon: Icon, children, className }: ChipProps) {
  return (
    <span className={cn("inline-flex shrink-0 items-center gap-1 whitespace-nowrap rounded-sm py-0.5 text-xs font-medium", tones[tone], className)}>
      {Icon && <Icon aria-hidden="true" size={12} className="shrink-0" />}
      {children}
    </span>
  )
}
