import { Link } from "react-router-dom"
import { History } from "lucide-react"
import { Button } from "../ui/Button"
import { EmptyState } from "../ui/EmptyState"
import { LoadingState } from "../ui/LoadingState"
import { agentKindLabel } from "../../lib/agentKind"
import { sessionStateLabel, type SessionEntry } from "../../lib/sessionHistory"
import { cn } from "../../lib/utils"
import { when, where } from "./sessionParts"
import type { useSessionList } from "./useSessionList"

// SessionList is the history's rows, newest first, with Show more while
// the server has another page. With none, it says whether the filters left
// none (and clears them) or there are none yet.
export function SessionList({ list, filtered, selected, onSelect, onClearFilters }: {
  list: ReturnType<typeof useSessionList>
  filtered: boolean
  selected: number | null
  onSelect: (id: number) => void
  onClearFilters: () => void
}) {
  return <section aria-label="Sessions" className="min-w-0">
    {list.pending && <LoadingState label="Loading the history…" size="inline" />}
    {list.loaded && list.entries.length === 0 && (filtered
      ? <EmptyState icon={History} title="No sessions match" action={<Button variant="outline" onClick={onClearFilters}>Clear filters</Button>} />
      : <EmptyState icon={History} title="No sessions yet" action={<Button variant="outline" asChild><Link to="/agents">Open Agents</Link></Button>} />)}
    <ul className="m-0 flex list-none flex-col gap-1 p-0">
      {list.entries.map((entry) => <SessionRow key={entry.id} entry={entry} selected={entry.id === selected} onSelect={() => onSelect(entry.id)} />)}
    </ul>
    {list.hasMore && <Button variant="outline" size="sm" className="mt-2" disabled={list.loadingMore} onClick={list.showMore}>
      {list.loadingMore ? "Loading…" : "Show more"}
    </Button>}
  </section>
}

function SessionRow({ entry, selected, onSelect }: { entry: SessionEntry; selected: boolean; onSelect: () => void }) {
  const title = entry.task_title || entry.task_id
  return <li aria-label={title}>
    <button type="button" onClick={onSelect} aria-current={selected || undefined}
      className={cn("flex w-full min-w-0 flex-col gap-0.5 rounded-md px-3 py-2 text-left hover:bg-lw-raised", selected && "bg-lw-raised")}>
      <span className="flex min-w-0 items-center gap-2">
        <span className="min-w-0 flex-1 truncate font-medium">{title}</span>
        <span className="shrink-0 text-xs text-lw-text-2">{agentKindLabel(entry.agent_kind)}</span>
      </span>
      <span className="flex min-w-0 flex-wrap gap-x-3 text-xs text-lw-text-2">
        <span>{sessionStateLabel(entry)}</span>
        <span>{when(entry.last_seen_at)}</span>
        {entry.source === "recovered" && <span>found by folder and time</span>}
        {!entry.task_exists && <span>task deleted</span>}
      </span>
      <span className="truncate font-lw-mono text-xs text-lw-text-2" title={where(entry)}>{where(entry)}</span>
      {entry.first_message && <span className="truncate text-xs text-lw-text-2">{entry.first_message}</span>}
      {entry.last_message && <span className="truncate text-xs text-lw-faint">{entry.last_message}</span>}
    </button>
  </li>
}
