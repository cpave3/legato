import { ArrowRight, RefreshCw } from "lucide-react"
import { useState } from "react"
import { Link } from "react-router-dom"
import { DesignStatusBadge } from "../components/design/DesignStatusBadge"
import { LoadingState } from "../components/ui/LoadingState"
import { useDesigns } from "../hooks/useDesign"
import type { DesignPageItem, DesignStatus } from "../lib/design"
import { missionPath } from "../lib/mission"
import { ago } from "../lib/workflowView"

const STATUSES: DesignStatus[] = ["proposed", "changes_requested", "approved", "rejected", "completed"]
const GROUPS: { group: DesignPageItem["group"]; name: string; empty: string }[] = [
  { group: "waiting", name: "Waiting for you", empty: "Nothing is waiting for you." },
  { group: "recent", name: "Recently updated", empty: "No other design changed in the last 7 days." },
  { group: "older", name: "Older", empty: "No older designs." },
]

// matches says whether a design's title or task holds the search.
function matches(design: DesignPageItem, search: string): boolean {
  if (!search) return true
  return [design.title, design.name, design.task_key, design.task_title].some(text => text?.toLowerCase().includes(search))
}

// DesignsPage is the Designs page (LEG-792): every design, those waiting for
// the operator first (proposed, or named by a workflow gate that waits),
// then those changed in the last 7 days, then the rest, decided designs on
// Done and archived tasks included. A search and a status filter narrow
// every group.
export function DesignsPage() {
  const { data, loading, error, refresh } = useDesigns()
  const [search, setSearch] = useState("")
  const [status, setStatus] = useState("")
  const query = search.trim().toLowerCase()
  const filtering = query !== "" || status !== ""
  const shown = (data?.designs ?? []).filter(design => matches(design, query) && (!status || design.status === status))
  const select = "min-h-11 rounded border border-zinc-700 bg-zinc-950 px-2 text-sm text-zinc-200"
  return <div className="flex h-full flex-col overflow-hidden bg-[var(--theme-canvas,#0a0a0f)] text-zinc-200">
    <header className="flex items-center justify-between border-b border-zinc-800 px-4 py-3 md:px-6 md:py-4"><h1 className="text-lg font-semibold">Designs</h1><button aria-label="Refresh designs" onClick={() => void refresh()} className="flex size-11 items-center justify-center rounded text-zinc-500 hover:bg-zinc-900"><RefreshCw size={16} /></button></header>
    <div className="flex-1 overflow-y-auto p-3 md:p-6">
      {loading && !data && <LoadingState label="Loading designs…" />}
      {error && <div role="alert" className="rounded border border-red-900 bg-red-950/40 p-3 text-sm text-red-300">{error}</div>}
      {data && <div className="mx-auto grid max-w-4xl gap-6">
        <div className="flex flex-wrap gap-3">
          <input type="search" aria-label="Search designs" placeholder="Search by title or task" value={search} onChange={event => setSearch(event.target.value)}
            className="min-h-11 min-w-0 basis-full rounded border border-zinc-700 bg-zinc-950 px-3 text-sm sm:basis-0 sm:flex-1 text-zinc-200 placeholder:text-zinc-600" />
          <label className="flex items-center gap-2 text-xs text-zinc-500">Status<select className={select} value={status} onChange={event => setStatus(event.target.value)}><option value="">Any</option>{STATUSES.map(s => <option key={s} value={s}>{s.replace(/_/g, " ")}</option>)}</select></label>
        </div>
        {GROUPS.map(({ group, name, empty }) => {
          const rows = shown.filter(design => design.group === group)
          return <section key={group} aria-label={name} className="grid gap-3">
            <h2 className="text-sm font-semibold text-zinc-400">{name}</h2>
            {rows.length === 0
              ? <p className="text-sm text-zinc-500">{filtering ? "No design matches." : empty}</p>
              : rows.map(design => <DesignRow key={design.design_id} design={design} origin={data.content_origin} />)}
          </section>
        })}
      </div>}
    </div>
  </div>
}

// DesignRow is one design: a link to it with its first frame's thumbnail,
// a link to its task, and the gate that waits on it, if any.
function DesignRow({ design, origin }: { design: DesignPageItem; origin: string }) {
  const updated = design.updated_at ? ago(design.updated_at) : ""
  // The thumbnail comes from the content origin, like the frames.
  const thumbnail = design.thumbnail_url && origin ? origin + design.thumbnail_url : ""
  return <div className="rounded border border-zinc-800 bg-zinc-950">
    <Link to={`/designs/${encodeURIComponent(design.design_id)}`} className="group flex items-start gap-3 p-4 hover:bg-zinc-900">
      {thumbnail
        ? <img src={thumbnail} alt="" referrerPolicy="no-referrer" loading="lazy" className="h-14 w-20 shrink-0 rounded border border-zinc-800 bg-zinc-900 object-cover object-top" />
        : <span aria-hidden="true" className="h-14 w-20 shrink-0 rounded border border-zinc-800 bg-zinc-900" />}
      <div className="min-w-0 flex-1">
        <div className="flex flex-wrap items-center gap-2">
          <DesignStatusBadge status={design.status} />
          <span className="text-xs text-zinc-600">rev {design.revision}</span>
          {updated && <span className="text-xs text-zinc-600">{updated === "now" ? "updated just now" : `updated ${updated} ago`}</span>}
        </div>
        <h3 className="mt-1 break-words font-semibold text-zinc-100">{design.title || design.name}</h3>
        {design.summary && <p className="mt-1 line-clamp-2 text-sm text-zinc-400">{design.summary}</p>}
      </div>
      <ArrowRight size={16} className="mt-1 shrink-0" />
    </Link>
    <div className="flex flex-wrap items-center gap-2 border-t border-zinc-800 px-4 py-2 text-xs text-zinc-500">
      <Link to={missionPath(design.task_id)} className="min-w-0 break-words hover:text-zinc-200">
        <span className="font-mono">{design.task_key}</span>{design.task_title && <>{" "}<span className="text-zinc-400">{design.task_title}</span></>}
      </Link>
      {design.task_archived && <span className="rounded bg-zinc-800 px-1.5 py-0.5 text-[10px] uppercase text-zinc-400">archived</span>}
    </div>
    {design.gate && <div className="border-t border-zinc-800 px-4 py-3 text-sm">
      <p className="break-words text-zinc-200">{design.gate.title}</p>
      <p className="text-xs text-zinc-500">{design.gate.run_title} · <Link className="text-indigo-300 underline" to={`/workflows/runs/${encodeURIComponent(design.gate.run_id)}`}>Open run</Link></p>
    </div>}
  </div>
}
