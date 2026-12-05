import { RefreshCw } from "lucide-react"
import type { ReactNode } from "react"

import { useNow } from "../../hooks/useNow"
import { updatedWords } from "../../lib/shipping"
import { cn } from "../../lib/utils"
import { Button } from "../ui/Button"

interface PageHeaderProps {
  // The page's name, the same word as its rail label.
  title: string
  // How many things the page lists, when that helps.
  count?: number
  // View tabs, drawn under the title.
  tabs?: ReactNode
  // The page's own actions, at the right.
  actions?: ReactNode
  // When the page last read (epoch ms), shown as "Updated 2 min ago" with
  // the absolute time on hover; now is the clock to read it against (the
  // header's own, ticking every 15 s, unless given).
  updatedAt?: number
  now?: number
  // Given, the header offers Refresh.
  onRefresh?: () => void
  refreshing?: boolean
  className?: string
}

// PageHeader is the band every routed page starts with (DESIGN.md § Layout):
// the page's one h1, an optional count, actions at the right, optional tabs
// under it and a rule below.
export function PageHeader({ title, count, tabs, actions, updatedAt, now, onRefresh, refreshing = false, className }: PageHeaderProps) {
  const clock = useNow(15_000)
  return (
    <header className={cn("shrink-0 border-b border-lw-line bg-lw-ground px-4 pt-4 font-lw text-lw-text sm:px-6", tabs ? "pb-0" : "pb-4", className)}>
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <div className="flex min-w-0 items-baseline gap-2">
          <h1 className="m-0 truncate text-xl font-semibold leading-7">{title}</h1>
          {count !== undefined && <span className="text-sm tabular-nums text-lw-text-2">{count}</span>}
        </div>
        {(updatedAt || onRefresh || actions) && (
          <div className="flex flex-wrap items-center gap-2">
            {updatedAt ? <span title={new Date(updatedAt).toLocaleString()} className="text-xs text-lw-text-2">{updatedWords(updatedAt, now ?? clock)}</span> : null}
            {onRefresh && (
              <Button variant="outline" size="sm" disabled={refreshing} aria-busy={refreshing} onClick={onRefresh}>
                <RefreshCw size={14} aria-hidden="true" className={cn(refreshing && "animate-spin motion-reduce:animate-none")} />
                {refreshing ? "Refreshing" : "Refresh"}
              </Button>
            )}
            {actions}
          </div>
        )}
      </div>
      {tabs && <div className="mt-3 min-w-0">{tabs}</div>}
    </header>
  )
}
