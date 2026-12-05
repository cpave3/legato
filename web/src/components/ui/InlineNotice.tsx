import { AlertCircle, AlertTriangle, CheckCircle2, Info } from "lucide-react"
import type { HTMLAttributes } from "react"

import { cn } from "../../lib/utils"

type InlineNoticeVariant = "info" | "success" | "warning" | "error"

// Each notice is its state's wash and ink (DESIGN.md § Components): info is
// the complete state's, success running's, warning needs-attention's.
const variants = {
  info: { className: "border-lw-done/40 bg-lw-done-soft text-lw-done", Icon: Info },
  success: { className: "border-lw-live/40 bg-lw-live-soft text-lw-live", Icon: CheckCircle2 },
  warning: { className: "border-lw-needs/40 bg-lw-needs-soft text-lw-needs", Icon: AlertTriangle },
  error: { className: "border-lw-error/40 bg-lw-error-soft text-lw-error", Icon: AlertCircle },
} satisfies Record<InlineNoticeVariant, { className: string; Icon: typeof Info }>

interface InlineNoticeProps extends HTMLAttributes<HTMLDivElement> {
  variant?: InlineNoticeVariant
}

export function InlineNotice({ variant = "info", className, children, role, ...props }: InlineNoticeProps) {
  const { className: variantClassName, Icon } = variants[variant]

  return (
    <div
      role={role ?? (variant === "error" ? "alert" : "status")}
      className={cn("flex items-start gap-2 rounded-lg border px-3 py-2 text-sm", variantClassName, className)}
      {...props}
    >
      <Icon aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
      <div className="min-w-0">{children}</div>
    </div>
  )
}
