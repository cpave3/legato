import { RefreshCw, Search } from "lucide-react"
import type { ReactNode, Ref } from "react"

import { useNow } from "../../hooks/useNow"
import { updatedWords } from "../../lib/shipping"
import { cn } from "../../lib/utils"
import { useCommandPalette } from "../command-palette/CommandPaletteContext"
import { Button } from "../ui/Button"
import { guttersFor, pageWidths, usePageWidth, type PageWidth } from "./pageWidth"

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
  // The page's column (DESIGN.md § Page archetypes); the frame the header
  // is in gives it, else the full width.
  width?: PageWidth
  refreshRef?: Ref<HTMLButtonElement>
  className?: string
}

// PageHeader is the band every routed page starts with (DESIGN.md § Layout):
// the page's one h1, an optional count, actions at the right, optional tabs
// under it and a rule below. The rule runs the window's width; what is above
// it sits on the page's column, so the h1 lines up with the content.
export function PageHeader({ title, count, tabs, actions, updatedAt, now, onRefresh, refreshing = false, width, refreshRef, className }: PageHeaderProps) {
  const clock = useNow(15_000)
  const framed = usePageWidth()
  const column = width ?? framed
  const palette = useCommandPalette()
  return (
    <header className={cn("shrink-0 border-b border-lw-line bg-lw-ground pt-4 font-lw text-lw-text", tabs ? "pb-0" : "pb-4", className)}>
      <div data-page-column={column} className={cn("mx-auto w-full min-w-0", pageWidths[column], guttersFor(column))}>
        <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-4 gap-y-2">
          <div className="flex min-w-0 items-baseline gap-2">
            <h1 className="m-0 truncate text-xl font-semibold leading-7">{title}</h1>
            {count !== undefined && <span className="text-sm tabular-nums text-lw-text-2">{count}</span>}
          </div>
          {(updatedAt || onRefresh || actions || palette) && (
            <div className="flex flex-wrap items-center gap-2">
              {updatedAt ? <span title={new Date(updatedAt).toLocaleString()} className="text-xs text-lw-text-2">{updatedWords(updatedAt, now ?? clock)}</span> : null}
              {onRefresh && (
                <Button asChild variant="outline" size="sm">
                  <button ref={refreshRef} type="button" disabled={refreshing} aria-busy={refreshing} onClick={onRefresh}>
                    <RefreshCw size={14} aria-hidden="true" className={cn(refreshing && "animate-spin motion-reduce:animate-none")} />
                    {refreshing ? "Refreshing" : "Refresh"}
                  </button>
                </Button>
              )}
              {actions}
              {palette && (
                <button
                  type="button"
                  onClick={palette.openPalette}
                  aria-label="Open command palette"
                  title="Search agents"
                  className="flex size-11 shrink-0 items-center justify-center rounded-lg border border-lw-line-strong bg-lw-raised text-lw-text shadow-[var(--shadow-lw-control)] transition-colors hover:bg-lw-selected md:hidden"
                >
                  <Search size={18} aria-hidden="true" />
                </button>
              )}
            </div>
          )}
        </div>
        {tabs && <div className="mt-3 min-w-0">{tabs}</div>}
      </div>
    </header>
  )
}
