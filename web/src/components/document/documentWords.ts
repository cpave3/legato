import { Check, CheckCheck, Circle, Diamond, FileCheck, RotateCcw, X, type LucideIcon } from "lucide-react"

import type { ChipTone } from "../ui/Chip"
import { sentenceCase } from "../../lib/sentenceCase"
import { ago } from "../../lib/workflowView"

// The words and looks the plan and design pages share: a status's word,
// tone and icon, and when a row last changed.

const STATUSES: Record<string, { label: string; tone: ChipTone; icon: LucideIcon }> = {
  proposed: { label: "Proposed", tone: "needs", icon: Diamond },
  changes_requested: { label: "Changes requested", tone: "idle", icon: RotateCcw },
  approved: { label: "Approved", tone: "live", icon: Check },
  rejected: { label: "Rejected", tone: "error", icon: X },
  completed: { label: "Completed", tone: "done", icon: CheckCheck },
  published: { label: "Published", tone: "idle", icon: FileCheck },
}

// sentence is a status from the server ("changes_requested") as words.
export function sentence(word: string) {
  return sentenceCase(word.replace(/_/g, " "))
}

// statusLabel is a status's word, for a filter's options too.
export function statusLabel(status: string) {
  return STATUSES[status]?.label ?? sentence(status)
}

export function statusLook(status: string): { tone: ChipTone; icon: LucideIcon } {
  return STATUSES[status] ?? { tone: "idle", icon: Circle }
}

// updatedText says when a row last changed, from ago's "now" or "5m".
export function updatedText(updatedAt: string) {
  const since = updatedAt ? ago(updatedAt) : ""
  if (!since) return ""
  return since === "now" ? "Updated just now" : `Updated ${since} ago`
}

