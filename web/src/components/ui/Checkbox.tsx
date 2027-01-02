import { Check } from "lucide-react"
import type { ReactNode } from "react"

import { cn } from "../../lib/utils"

// Checkbox is the shared tick: a visually hidden native input driving a
// 20px box on a 44px row (36px from sm), so every spawn-dialog checkbox
// sizes the same. The label is the row; a sub-line sits under it in faint
// ink. ariaLabel names the box when the label carries a sub-line.
export function Checkbox({
  checked,
  onChange,
  disabled = false,
  ariaLabel,
  label,
  sub,
  layout = "top",
  className,
}: {
  checked: boolean
  onChange: (checked: boolean) => void
  disabled?: boolean
  ariaLabel?: string
  label: ReactNode
  sub?: ReactNode
  // "top" aligns the box with the first line for two-line rows; "center"
  // centres it in a single-line check panel.
  layout?: "top" | "center"
  className?: string
}) {
  return (
    <label
      className={cn(
        "flex min-h-11 cursor-pointer gap-2.5 px-0 py-2 text-sm text-lw-text-2 sm:min-h-9 sm:py-1.5 sm:text-[13px]",
        layout === "center" ? "items-center" : "items-start",
        disabled && "cursor-not-allowed opacity-50",
        className,
      )}
    >
      <input
        type="checkbox"
        checked={checked}
        disabled={disabled}
        aria-label={ariaLabel}
        onChange={(event) => onChange(event.target.checked)}
        className="peer sr-only"
      />
      <span
        aria-hidden="true"
        data-checkbox-box
        className={cn(
          "grid size-5 shrink-0 place-items-center rounded-sm border-[1.5px] border-lw-line-strong bg-lw-ground transition-colors",
          "peer-checked:border-lw-accent peer-checked:bg-lw-accent",
          "peer-focus-visible:ring-2 peer-focus-visible:ring-[color:var(--theme-focus,var(--color-lw-accent))] peer-focus-visible:ring-offset-1 peer-focus-visible:ring-offset-lw-ground",
          layout === "top" && "mt-0.5",
          "[&>svg]:hidden peer-checked:[&>svg]:block",
        )}
      >
        <Check aria-hidden="true" className="size-3.5 text-[var(--theme-canvas,#fff)]" />
      </span>
      <span className="min-w-0 flex-1 pt-px">
        <span className="font-medium text-lw-text">{label}</span>
        {sub && <span className="mt-0.5 block text-xs leading-4 text-lw-faint">{sub}</span>}
      </span>
    </label>
  )
}
