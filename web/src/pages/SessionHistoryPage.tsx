import { Link, useSearchParams } from "react-router-dom"
import { ArrowLeft } from "lucide-react"
import { PageHeader } from "../components/shell/PageHeader"
import { Button } from "../components/ui/Button"
import { InlineNotice } from "../components/ui/InlineNotice"
import { SessionDetailPanel } from "../components/session-history/SessionDetailPanel"
import { SessionList } from "../components/session-history/SessionList"
import { SessionSearch } from "../components/session-history/SessionSearch"
import { hasFilters } from "../components/session-history/sessionParts"
import { useSessionList } from "../components/session-history/useSessionList"
import { useSessionSearch } from "../components/session-history/useSessionSearch"
import { useServer } from "../hooks/useServer"
import type { SessionFilters } from "../lib/sessionHistory"
import { cn } from "../lib/utils"

const PAGE = 50

// SessionHistoryPage is the session history: every conversation the
// agents of this Legato had, searchable, with Restore and Forget.
export function SessionHistoryPage() {
  const { baseUrl } = useServer()
  const [params, setParams] = useSearchParams()
  const task = params.get("task") ?? ""
  const selected = Number(params.get("session") ?? "") || null
  const search = useSessionSearch(params.get("q") ?? "")
  const { q, agent_kind, state, repo } = search.settled
  const filters: SessionFilters = { q, agent_kind, state, task, repo, limit: PAGE }
  const list = useSessionList(baseUrl, filters)

  const setParam = (key: string, value: string) => {
    const next = new URLSearchParams(params)
    if (value) next.set(key, value)
    else next.delete(key)
    setParams(next, { replace: true })
  }

  const clearFilters = () => {
    search.clear()
    setParam("task", "")
  }

  return <div className="flex min-h-0 w-full flex-1 flex-col text-lw-text">
    <PageHeader title="Session history" actions={
      <Button variant="ghost" size="sm" asChild>
        <Link to="/agents"><ArrowLeft size={14} aria-hidden="true" />Agents</Link>
      </Button>
    } />
    <main className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto p-4 sm:px-6">
      <SessionSearch values={search.values} onChange={search.set} task={task} onClearTask={() => setParam("task", "")} />

      {list.error && <InlineNotice variant="error">Could not load the history: {list.error}</InlineNotice>}
      <div className={cn("grid gap-4", selected && "md:grid-cols-[minmax(0,1fr)_minmax(0,24rem)]")}>
        <SessionList list={list} filtered={hasFilters(filters)} selected={selected} onSelect={(id) => setParam("session", String(id))} onClearFilters={clearFilters} />
        {selected && <SessionDetailPanel key={selected} id={selected} onClose={() => setParam("session", "")} />}
      </div>
    </main>
  </div>
}
