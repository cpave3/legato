// The Settings page's header: the title, the server in use (a link to
// Connections), the search box, and the restart bar while changes wait.
import type { KeyboardEvent, RefObject } from "react"
import { Link } from "react-router-dom"
import type { WaitingChange } from "../../lib/pendingRestart"
import { RestartBar } from "./RestartSettings"

export function SettingsHeader({ headerRef, searchBox, server, serverUrl, search, wide, changes, baseUrl }: {
  headerRef: RefObject<HTMLElement | null>
  searchBox: RefObject<HTMLInputElement | null>
  server: string
  serverUrl: string
  search: {
    query: string
    searching: boolean
    change: (value: string) => void
    clear: () => void
    onKeyDown: (e: KeyboardEvent<HTMLInputElement>) => void
  }
  wide: boolean
  changes: WaitingChange[]
  baseUrl: string
}) {
  return <header ref={headerRef} className="sticky top-0 z-10 border-b border-lw-line bg-lw-ground px-4 py-3 md:px-8">
    <div className="mx-auto flex max-w-6xl flex-wrap items-center gap-x-4 gap-y-2">
      <h1 className="text-lg font-semibold">Settings</h1>
      <Link to="#connections/this-browser" className="inline-flex min-h-8 max-w-[16rem] items-center gap-2 rounded-lg border border-lw-line bg-lw-surface px-2.5 text-sm text-lw-text-2 hover:text-lw-text" title={`Server: ${serverUrl}`} aria-label={`Server: ${serverUrl}`}>
        <span className="h-2 w-2 shrink-0 rounded-full bg-lw-live" aria-hidden />
        <span className="truncate">{server}</span>
      </Link>
      <span className="flex w-full items-center gap-2 sm:ml-auto sm:w-96">
        <input ref={searchBox} type="search" aria-label="Search settings" placeholder="Search settings, keys and values" value={search.query}
          onChange={(event) => search.change(event.target.value)} onKeyDown={search.onKeyDown}
          className="min-h-9 w-full rounded-lg border border-lw-line-strong bg-lw-raised px-3 text-sm" />
        {/* On a phone, search is a page of its own, left with Cancel. */}
        {!wide && search.searching && <button type="button" onClick={search.clear} className="min-h-9 px-1 text-sm text-lw-link">Cancel</button>}
        {wide && <kbd className="rounded border border-lw-line px-1.5 font-lw-mono text-[11px] text-lw-text-2" aria-hidden>/</kbd>}
      </span>
    </div>
    {changes.length > 0 && <div className="-mx-4 -mb-3 mt-3 md:-mx-8"><RestartBar changes={changes} baseUrl={baseUrl} /></div>}
  </header>
}
