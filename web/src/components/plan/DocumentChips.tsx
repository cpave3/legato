import { Check, CheckCheck, Circle, ClipboardList, Diamond, FileCheck, RotateCcw, X, type LucideIcon } from "lucide-react"

import { Chip, type ChipTone } from "../ui/Chip"

// The chips a plan or a design carries (DESIGN.md § Components): what it
// stands at, as a state's wash, icon and word; and what kind of document it
// is, as a neutral chip. Both in sentence case.

const STATUSES: Record<string, { label: string; tone: ChipTone; icon: LucideIcon }> = {
  proposed: { label: "Proposed", tone: "needs", icon: Diamond },
  changes_requested: { label: "Changes requested", tone: "idle", icon: RotateCcw },
  approved: { label: "Approved", tone: "live", icon: Check },
  rejected: { label: "Rejected", tone: "error", icon: X },
  completed: { label: "Completed", tone: "done", icon: CheckCheck },
  published: { label: "Published", tone: "idle", icon: FileCheck },
}

function sentence(word: string) {
  const words = word.replace(/_/g, " ")
  return words.charAt(0).toUpperCase() + words.slice(1)
}

// statusLabel is a status's word, for a filter's options too.
export function statusLabel(status: string) {
  return STATUSES[status]?.label ?? sentence(status)
}

export function StatusChip({ status }: { status: string }) {
  const known = STATUSES[status]
  return <Chip tone={known?.tone ?? "idle"} icon={known?.icon ?? Circle}>{statusLabel(status)}</Chip>
}

// KindChip names a plan's kind: Plan, Spec, Triage or Design.
export function KindChip({ kind }: { kind?: string }) {
  return <Chip icon={ClipboardList}>{sentence(kind || "plan")}</Chip>
}
