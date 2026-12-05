import type { RefObject } from "react"

import type { RemoteSearchResult } from "../../lib/board-types"
import { providerLabel } from "../../lib/providers"
import { cn } from "../../lib/utils"
import { Chip } from "../ui/Chip"

// The Import ticket dialog's sections. See ImportRemoteModal.tsx.

const fieldClass = "min-h-11 w-full rounded-md border border-lw-line-strong bg-lw-ground px-3 text-sm text-lw-text outline-none focus:border-lw-accent focus:ring-1 focus:ring-lw-accent"

// The search, and where an import lands: a workspace (or none) and a
// column (or the provider's default).
export function ImportFields({ inputRef, query, onQuery, workspaces, workspaceId, onWorkspace, columns, column, onColumn }: {
  inputRef: RefObject<HTMLInputElement | null>
  query: string
  onQuery: (query: string) => void
  workspaces: { id: number; name: string; color: string }[]
  workspaceId: number | null
  onWorkspace: (id: number | null) => void
  columns: string[]
  column: string
  onColumn: (column: string) => void
}) {
  return (
    <div className="grid gap-2 px-4 py-2 sm:grid-cols-[minmax(0,1fr)_9rem_9rem]">
      <label className="space-y-1 text-xs text-lw-text-2">Search tickets<input
        ref={inputRef}
        data-autofocus
        aria-label="Search"
        type="text"
        value={query}
        onChange={(e) => onQuery(e.target.value)}
        placeholder="Type to search..."
        className={fieldClass}
      />
      </label>
      <label className="space-y-1 text-xs text-lw-text-2">Workspace<select
        aria-label="Workspace"
        value={workspaceId ?? ""}
        onChange={(event) => onWorkspace(event.target.value ? Number(event.target.value) : null)}
        className={fieldClass}
      >
        <option value="">No workspace</option>
        {workspaces.map((workspace) => <option key={workspace.id} value={workspace.id}>{workspace.name}</option>)}
      </select></label>
      <label className="space-y-1 text-xs text-lw-text-2">Column<select
        aria-label="Column"
        value={column}
        onChange={(event) => onColumn(event.target.value)}
        className={fieldClass}
      >
        <option value="">Provider default</option>
        {columns.map((name) => <option key={name} value={name}>{name}</option>)}
      </select></label>
    </div>
  )
}

function ResultRow({ result, highlighted, importingID, onImport }: { result: RemoteSearchResult; highlighted: boolean; importingID: string; onImport: (result: RemoteSearchResult) => void }) {
  return (
    <div
      data-remote-result
      onClick={() => !importingID && onImport(result)}
      aria-disabled={Boolean(importingID)}
      className={cn(
        "cursor-pointer rounded-md px-3 py-2 text-sm transition-colors",
        importingID && "pointer-events-none opacity-50",
        highlighted
          ? "bg-lw-selected text-lw-text"
          : "text-lw-text hover:bg-lw-raised"
      )}
    >
      <div className="flex items-center gap-2">
        {result.provider && (
          <Chip className="shrink-0"><span data-provider>{providerLabel(result.provider) || result.provider}</span></Chip>
        )}
        <span className="shrink-0 font-lw-mono text-xs text-lw-text-2">{result.id}</span>
        <span className="truncate">{importingID === result.id ? "Importing…" : result.summary}</span>
        <span className="ml-auto text-xs text-lw-text-2">{result.status}</span>
      </div>
    </div>
  )
}

// The results: Searching while a search runs, No results when a search of
// two letters or more found none, else a row each.
export function ResultList({ loading, searched, results, cursor, importingID, onImport }: {
  loading: boolean
  searched: boolean
  results: RemoteSearchResult[]
  cursor: number
  importingID: string
  onImport: (result: RemoteSearchResult) => void
}) {
  return (
    <div className="max-h-80 overflow-y-auto px-2 pb-2">
      {loading ? <p role="status" className="m-0 px-3 py-6 text-center text-sm text-lw-text-2">Searching...</p> : <>
        {searched && results.length === 0 && (
          <p className="m-0 px-3 py-6 text-center text-sm text-lw-text-2">No results</p>
        )}
        {results.map((r, i) => <ResultRow key={`${r.provider ?? ""}:${r.id}`} result={r} highlighted={i === cursor} importingID={importingID} onImport={onImport} />)}
      </>}
    </div>
  )
}
