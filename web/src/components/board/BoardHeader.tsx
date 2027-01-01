import { useLayoutEffect, useRef, useState } from "react"
import { createPortal } from "react-dom"
import { CircleHelp, Download, MoreHorizontal, Plus, RefreshCw, Search } from "lucide-react"
import type { Workspace } from "../../lib/board-types"
import { cn } from "../../lib/utils"
import { PageHeader } from "../shell/PageHeader"
import { Button } from "../ui/Button"
import { useMenuLayer } from "../ui/useMenuLayer"
import type { Overlay } from "./boardOverlay"
import { WorkspaceFilter } from "./WorkspaceFilter"

interface HeaderProps {
  // How many cards the board shows, after the filter.
  count: number
  query: string
  onQuery: (query: string) => void
  workspaces: Workspace[]
  workspace: string
  onWorkspace: (workspace: string) => void
  onNewWorkspace?: () => void
  onOpen: (overlay: Overlay) => void
}

function CardFilter({ value, onChange, className, autoFocus }: { value: string; onChange: (value: string) => void; className?: string; autoFocus?: boolean }) {
  return (
    <label className={cn("flex h-9 shrink-0 items-center gap-1.5 rounded-md border border-lw-line-strong bg-lw-ground px-2.5 text-lw-text-2 focus-within:border-lw-accent focus-within:ring-1 focus-within:ring-lw-accent", className)}>
      <Search size={14} aria-hidden="true" />
      <input
        aria-label="Filter cards"
        placeholder="Filter cards"
        value={value}
        autoFocus={autoFocus}
        onChange={(event) => onChange(event.target.value)}
        onKeyDown={(event) => {
          if (event.key !== "Escape") return
          event.preventDefault()
          onChange("")
          event.currentTarget.blur()
        }}
        className="w-full min-w-0 bg-transparent text-sm text-lw-text outline-none placeholder:text-lw-text-2"
      />
    </label>
  )
}

function NewCardButton({ onOpen, size }: { onOpen: (overlay: Overlay) => void; size: "sm" | "default" }) {
  return (
    <Button size={size} onClick={() => onOpen({ kind: "create" })}>
      <Plus size={16} aria-hidden="true" />
      New card
    </Button>
  )
}

const menuItem = "flex min-h-11 w-full items-center gap-3 rounded-md px-3 text-left text-sm text-lw-text hover:bg-lw-raised focus:bg-lw-raised focus:outline-none"

// The phone header's less used actions, behind one button: Import and the
// keyboard reference.
function MoreActions({ onOpen }: { onOpen: (overlay: Overlay) => void }) {
  const [open, setOpen] = useState(false)
  // The shared Button takes no ref; the menu finds its trigger in this box.
  const box = useRef<HTMLSpanElement>(null)
  const trigger = useRef<HTMLButtonElement | null>(null)
  const menu = useRef<HTMLDivElement>(null)
  useLayoutEffect(() => { trigger.current = box.current?.querySelector("button") ?? null })
  const close = () => setOpen(false)
  const { restoreFocus } = useMenuLayer({ open, onOpen: () => setOpen(true), onClose: close, containerRef: menu, triggerRef: trigger, align: "right" })
  const pick = (overlay: Overlay) => {
    restoreFocus()
    close()
    onOpen(overlay)
  }
  return (
    <>
      <span ref={box} className="contents"><Button variant="outline" size="icon" aria-label="More actions" aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen((value) => !value)}>
        <MoreHorizontal size={18} aria-hidden="true" />
      </Button></span>
      {open && createPortal(
        <div ref={menu} role="menu" aria-label="More actions" className="z-40 w-56 rounded-lg border border-lw-line-strong bg-lw-surface p-1 font-lw shadow-[var(--shadow-lw-overlay)]">
          <button type="button" role="menuitem" title="Import ticket (i)" onClick={() => pick({ kind: "import" })} className={menuItem}>
            <Download size={16} aria-hidden="true" className="text-lw-text-2" />Import ticket
          </button>
          <button type="button" role="menuitem" onClick={() => pick({ kind: "help" })} className={menuItem}>
            <CircleHelp size={16} aria-hidden="true" className="text-lw-text-2" />Keyboard shortcuts
          </button>
        </div>,
        document.body,
      )}
    </>
  )
}

// The head of the board on a phone: its filters behind a button, Import
// and the keyboard reference under More actions.
export function MobileBoardHeader({ count, query, onQuery, workspaces, workspace, onWorkspace, onNewWorkspace, onOpen }: HeaderProps) {
  const [filterOpen, setFilterOpen] = useState(false)
  return (
    <div data-testid="board-header-mobile" className="md:hidden">
      <PageHeader
        title="Board"
        count={count}
        actions={<>
          <Button
            variant="outline"
            size="icon"
            aria-label="Filter"
            aria-expanded={filterOpen}
            onClick={() => setFilterOpen((open) => !open)}
            className={cn((filterOpen || query) && "bg-lw-selected")}
          >
            <Search size={18} aria-hidden="true" />
          </Button>
          <MoreActions onOpen={onOpen} />
          <NewCardButton onOpen={onOpen} size="default" />
        </>}
        tabs={filterOpen ? (
          <div className="flex flex-col gap-2 pb-3">
            <CardFilter className="h-11 w-full" autoFocus value={query} onChange={onQuery} />
            <WorkspaceFilter workspaces={workspaces} active={workspace} onChange={onWorkspace} onNewWorkspace={onNewWorkspace} />
          </div>
        ) : undefined}
      />
    </div>
  )
}

export function BoardHeader({ count, query, onQuery, workspaces, workspace, onWorkspace, onNewWorkspace, onOpen, syncing, onSync }: HeaderProps & {
  syncing: boolean
  onSync: () => Promise<void>
}) {
  return (
    <div data-testid="board-header" className="hidden md:block">
      <PageHeader
        title="Board"
        count={count}
        actions={<>
          <WorkspaceFilter className="max-w-[40vw]" workspaces={workspaces} active={workspace} onChange={onWorkspace} onNewWorkspace={onNewWorkspace} />
          <CardFilter className="w-[220px]" value={query} onChange={onQuery} />
          <Button variant="ghost" size="icon-sm" aria-label="Sync providers" title="Sync providers" onClick={() => void onSync()} disabled={syncing} aria-busy={syncing}>
            <RefreshCw size={16} aria-hidden="true" className={cn(syncing && "animate-spin motion-reduce:animate-none")} />
          </Button>
          <Button variant="ghost" size="icon-sm" aria-label="Keyboard shortcuts" title="Keyboard shortcuts (?)" onClick={() => onOpen({ kind: "help" })}>
            <CircleHelp size={16} aria-hidden="true" />
          </Button>
          <Button variant="outline" size="sm" aria-label="Import ticket" title="Import ticket (i)" onClick={() => onOpen({ kind: "import" })}>
            <Download size={14} aria-hidden="true" />
            Import
          </Button>
          <NewCardButton onOpen={onOpen} size="sm" />
        </>}
      />
    </div>
  )
}
