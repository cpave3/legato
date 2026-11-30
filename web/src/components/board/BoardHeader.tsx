import { useState } from "react"
import { CircleHelp, Download, Plus, RefreshCw, Search } from "lucide-react"
import type { Workspace } from "../../lib/board-types"
import type { Overlay } from "./boardOverlay"
import { WorkspaceFilter } from "./WorkspaceFilter"

interface HeaderProps {
  query: string
  onQuery: (query: string) => void
  workspaces: Workspace[]
  workspace: string
  onWorkspace: (workspace: string) => void
  onOpen: (overlay: Overlay) => void
}

function CardFilter({ value, onChange, className, autoFocus }: { value: string; onChange: (value: string) => void; className?: string; autoFocus?: boolean }) {
  return (
    <label className={`flex h-8 shrink-0 items-center gap-1.5 rounded-md border border-lw-line bg-lw-surface px-2.5 text-lw-faint focus-within:border-lw-accent-ring ${className ?? ""}`}>
      <Search size={13} aria-hidden="true" />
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
        className="w-full min-w-0 bg-transparent text-[13px] text-lw-text outline-none placeholder:text-lw-faint"
      />
    </label>
  )
}

// The head of the board on a phone, its filters behind a button.
export function MobileBoardHeader({ query, onQuery, workspaces, workspace, onWorkspace, onOpen }: HeaderProps) {
  const [filterOpen, setFilterOpen] = useState(false)
  return (
    <header data-testid="board-header-mobile" className="flex flex-col gap-3 px-4 pb-2.5 pt-4 md:hidden">
      <div className="flex items-center justify-between">
        <h1 className="m-0 text-2xl font-semibold leading-[30px]">Board</h1>
        <div className="flex gap-1">
          <button type="button" aria-label="Keyboard shortcuts" onClick={() => onOpen({ kind: "help" })} className="flex h-11 w-11 items-center justify-center rounded-full border border-lw-line-strong bg-lw-raised text-lw-text"><CircleHelp size={17} aria-hidden="true" /></button>
          <button
            type="button"
            aria-label="Filter"
            aria-expanded={filterOpen}
            onClick={() => setFilterOpen((open) => !open)}
            className={`flex h-11 w-11 items-center justify-center rounded-full border border-lw-line-strong ${filterOpen || query ? "bg-lw-selected text-lw-text" : "bg-lw-raised text-lw-text"}`}
          >
            <Search size={17} aria-hidden="true" />
          </button>
          <button
            type="button"
            aria-label="Import ticket"
            title="Import ticket (i)"
            onClick={() => onOpen({ kind: "import" })}
            className="flex h-11 w-11 items-center justify-center rounded-full border border-lw-line-strong bg-lw-raised text-lw-text"
          >
            <Download size={17} aria-hidden="true" />
          </button>
          <button
            type="button"
            aria-label="New card"
            onClick={() => onOpen({ kind: "create" })}
            className="flex h-11 w-11 items-center justify-center rounded-full bg-lw-accent text-[var(--theme-canvas,#fff)]"
          >
            <Plus size={20} aria-hidden="true" />
          </button>
        </div>
      </div>
      {filterOpen && (
        <div className="flex flex-col gap-2">
          <CardFilter className="h-10 w-full" autoFocus value={query} onChange={onQuery} />
          <WorkspaceFilter workspaces={workspaces} active={workspace} onChange={onWorkspace} />
        </div>
      )}
    </header>
  )
}

export function BoardHeader({ query, onQuery, workspaces, workspace, onWorkspace, onOpen, countLabel, syncing, onSync }: HeaderProps & {
  countLabel: string
  syncing: boolean
  onSync: () => Promise<void>
}) {
  return (
    <header data-testid="board-header" className="hidden items-center justify-between gap-4 border-b border-[var(--theme-border,#222228)] px-5 py-3.5 md:flex">
      <div className="flex min-w-0 items-baseline gap-3">
        <h1 className="m-0 text-lg font-semibold leading-6">Board</h1>
        <span className="truncate text-[13px] text-lw-text-2">{countLabel}</span>
      </div>
      <div className="flex min-w-0 flex-wrap items-center justify-end gap-2">
        <button type="button" aria-label="Keyboard shortcuts" onClick={() => onOpen({ kind: "help" })} className="flex h-11 w-11 shrink-0 items-center justify-center rounded-md text-lw-text-2 hover:bg-lw-raised hover:text-lw-text"><CircleHelp size={17} aria-hidden="true" /></button>
        <WorkspaceFilter
          className="max-w-[40vw]"
          workspaces={workspaces}
          active={workspace}
          onChange={onWorkspace}
        />
        <CardFilter className="w-[220px]" value={query} onChange={onQuery} />
        <button
          aria-label="Sync providers"
          title="Sync providers"
          onClick={() => void onSync()}
          disabled={syncing}
          className="flex h-8 w-8 items-center justify-center rounded-md text-lw-text-2 hover:bg-lw-raised hover:text-lw-text disabled:cursor-wait disabled:opacity-60"
        >
          <RefreshCw size={15} className={syncing ? "animate-spin" : ""} />
        </button>
        <button
          type="button"
          aria-label="Import ticket"
          title="Import ticket (i)"
          onClick={() => onOpen({ kind: "import" })}
          className="flex h-8 items-center gap-1.5 rounded-md border border-lw-line-strong px-3 text-[13px] text-lw-text-2 hover:bg-lw-raised hover:text-lw-text"
        >
          <Download size={14} aria-hidden="true" />
          Import
        </button>
        <button
          onClick={() => onOpen({ kind: "create" })}
          className="h-8 rounded-md bg-lw-accent px-3.5 text-[13px] font-medium text-[var(--theme-canvas,#fff)] hover:brightness-110"
        >
          + New card
        </button>
      </div>
    </header>
  )
}
