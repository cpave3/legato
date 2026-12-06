// The Settings page's header: the shared page band with the title, the
// server in use (a link to Connections) and the search box, then the
// restart bar while changes wait.
import type { KeyboardEvent, RefObject } from "react"
import { Link } from "react-router-dom"
import type { WaitingChange } from "../../lib/pendingRestart"
import { PageHeader } from "../../components/shell/PageHeader"
import { Button } from "../../components/ui/Button"
import { fieldFocus } from "../../components/ui/fieldFocus"
import { RestartBar } from "../../components/settings/RestartSettings"

interface Search {
  query: string
  searching: boolean
  change: (value: string) => void
  clear: () => void
  onKeyDown: (e: KeyboardEvent<HTMLInputElement>) => void
}

// SearchBox is the settings search: on a phone, a page of its own left
// with Cancel; on a wide screen, / focuses it.
function SearchBox({ searchBox, search, wide }: { searchBox: RefObject<HTMLInputElement | null>; search: Search; wide: boolean }) {
  return <span className="flex w-full items-center gap-2 lg:w-96">
    <input ref={searchBox} type="search" aria-label="Search settings" placeholder="Search settings, keys and values" value={search.query}
      onChange={(event) => search.change(event.target.value)} onKeyDown={search.onKeyDown}
      className={`min-h-9 w-full rounded-md border border-lw-line-strong bg-lw-ground px-3 text-sm text-lw-text placeholder:text-lw-faint focus:outline-none ${fieldFocus}`} />
    {!wide && search.searching && <Button variant="ghost" size="sm" onClick={search.clear}>Cancel</Button>}
    {wide && <kbd className="rounded-sm border border-lw-line px-1.5 font-lw-mono text-xs text-lw-text-2" aria-hidden>/</kbd>}
  </span>
}

export function SettingsHeader({ headerRef, searchBox, server, serverUrl, search, wide, changes, baseUrl }: {
  headerRef: RefObject<HTMLDivElement | null>
  searchBox: RefObject<HTMLInputElement | null>
  server: string
  serverUrl: string
  search: Search
  wide: boolean
  changes: WaitingChange[]
  baseUrl: string
}) {
  const serverLink = <Link to="#connections/this-browser" className="inline-flex min-h-9 max-w-[16rem] items-center gap-2 rounded-md border border-lw-line-strong px-3 text-sm text-lw-text-2 transition-colors hover:bg-lw-raised hover:text-lw-text" title={`Server: ${serverUrl}`} aria-label={`Server: ${serverUrl}`}>
    <span className="h-2 w-2 shrink-0 rounded-full bg-lw-live" aria-hidden />
    <span className="truncate">{server}</span>
  </Link>
  const box = <SearchBox searchBox={searchBox} search={search} wide={wide} />
  // On a wide screen the search sits with the server at the right; below
  // that it takes the band's full width under the title.
  return <div ref={headerRef} className="sticky top-0 z-10">
    <PageHeader title="Settings" className="[&>div]:max-w-6xl [&>div]:px-4 md:[&>div]:px-8" actions={wide ? <>{serverLink}{box}</> : serverLink}
      tabs={wide ? undefined : <div className="pb-3">{box}</div>} />
    {changes.length > 0 && <RestartBar changes={changes} baseUrl={baseUrl} />}
  </div>
}
