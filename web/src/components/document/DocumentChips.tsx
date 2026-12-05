import { ClipboardList } from "lucide-react"

import { Chip } from "../ui/Chip"
import { sentence, statusLabel, statusLook } from "./documentWords"

// The chips a plan or a design carries (DESIGN.md § Components): what it
// stands at, as a state's wash, icon and word; and what kind of document it
// is, as a neutral chip. Both in sentence case.

export function StatusChip({ status }: { status: string }) {
  const look = statusLook(status)
  return <Chip tone={look.tone} icon={look.icon}>{statusLabel(status)}</Chip>
}

// KindChip names a plan's kind: Plan, Spec, Triage or Design.
export function KindChip({ kind }: { kind?: string }) {
  return <Chip icon={ClipboardList}>{sentence(kind || "plan")}</Chip>
}
