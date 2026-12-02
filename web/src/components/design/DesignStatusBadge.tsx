import { cn } from "../../lib/utils"
import type { DesignStatus } from "../../lib/design"

const STATUS_TONE: Record<DesignStatus, string> = {
  proposed: "bg-lw-needs-soft text-lw-needs",
  changes_requested: "bg-lw-needs-soft text-lw-needs",
  approved: "bg-lw-live-soft text-lw-live",
  completed: "bg-lw-done-soft text-lw-done",
  rejected: "bg-lw-error-soft text-lw-error",
}

export function DesignStatusBadge({ status }: { status: DesignStatus }) {
  return <span className={cn("rounded px-1.5 font-lw-mono text-[11px] uppercase", STATUS_TONE[status] ?? "bg-lw-idle-soft text-lw-text-2")}>{status.replace(/_/g, " ")}</span>
}
