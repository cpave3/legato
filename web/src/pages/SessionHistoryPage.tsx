import { Link, useSearchParams } from "react-router-dom"
import { ArrowLeft } from "lucide-react"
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

  return <main className="mx-auto flex w-full max-w-6xl flex-col gap-4 p-4 text-lw-text md:p-8">
    <div className="flex flex-wrap items-center gap-3">
      <Link to="/agents" className="flex items-center gap-1 text-sm text-lw-link" aria-label="Back to agents"><ArrowLeft size={14} aria-hidden="true" />Agents</Link>
      <h1 className="m-0 text-xl font-semibold">Session history</h1>
    </div>
    <p className="m-0 text-sm text-lw-text-2">Every conversation the agents of this Legato had. Restore one to start it again where it was.</p>

    <SessionSearch values={search.values} onChange={search.set} task={task} onClearTask={() => setParam("task", "")} />

    {list.error && <InlineNotice variant="error">Could not load the history: {list.error}</InlineNotice>}
    <div className={cn("grid gap-4", selected && "md:grid-cols-[minmax(0,1fr)_minmax(0,24rem)]")}>
      <SessionList list={list} filtered={hasFilters(filters)} selected={selected} onSelect={(id) => setParam("session", String(id))} />
      {selected && <SessionDetailPanel key={selected} id={selected} onClose={() => setParam("session", "")} />}
    </div>
  </main>
}
