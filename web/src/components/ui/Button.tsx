import { Slot } from "@radix-ui/react-slot"
import { cva, type VariantProps } from "class-variance-authority"
import type { ButtonHTMLAttributes } from "react"

import { cn } from "../../lib/utils"

// The variants follow DESIGN.md § Components: one primary per view or group,
// danger-outline for a destructive verb. All are drawn from the lw roles, so
// they follow every theme.
const buttonVariants = cva(
  "inline-flex shrink-0 items-center justify-center gap-2 rounded-md text-sm font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[color:var(--theme-focus,var(--color-lw-accent))] focus-visible:ring-offset-2 focus-visible:ring-offset-lw-ground disabled:pointer-events-none disabled:cursor-not-allowed disabled:opacity-50 [&_svg]:shrink-0",
  {
    variants: {
      variant: {
        primary: "bg-lw-accent text-[var(--theme-canvas,white)] hover:brightness-110",
        secondary: "bg-lw-raised text-lw-text hover:bg-lw-selected",
        outline: "border border-lw-line-strong bg-transparent text-lw-text hover:bg-lw-raised",
        ghost: "text-lw-text-2 hover:bg-lw-raised hover:text-lw-text",
        // The edge is the boundary role, not danger-line: a control edge
        // needs 3:1, and danger-line is 1.6:1 on the default ground.
        "danger-outline": "border border-lw-line-strong bg-transparent text-lw-danger hover:border-lw-danger hover:bg-lw-raised",
        // Deprecated: status fills on buttons are retired (DESIGN.md § Do's
        // and Don'ts). Use primary, outline or danger-outline; LEG-868
        // removes these once no page uses them.
        success: "bg-emerald-600 text-[var(--theme-canvas,#fff)] hover:bg-emerald-500",
        warning: "bg-amber-600 text-[var(--theme-canvas,#fff)] hover:bg-amber-500",
        destructive: "bg-red-600 text-[var(--theme-canvas,#fff)] hover:bg-red-500",
      },
      size: {
        sm: "min-h-9 px-3 text-xs",
        default: "min-h-11 px-4",
        icon: "size-11 p-0",
        "icon-sm": "size-9 p-0",
      },
    },
    defaultVariants: {
      variant: "primary",
      size: "default",
    },
  },
)

export interface ButtonProps
  extends ButtonHTMLAttributes<HTMLButtonElement>,
    VariantProps<typeof buttonVariants> {
  asChild?: boolean
}

export function Button({ asChild = false, className, type, variant, size, ...props }: ButtonProps) {
  const Component = asChild ? Slot : "button"

  return (
    <Component
      className={cn(buttonVariants({ variant, size }), className)}
      {...(!asChild ? { type: type ?? "button" } : {})}
      {...props}
    />
  )
}
