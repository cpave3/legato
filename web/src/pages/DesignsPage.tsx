import { Archive, ArrowRight, Frame } from "lucide-react"
import { useState } from "react"
import { Link } from "react-router-dom"
import { DesignStatusBadge } from "../components/design/DesignStatusBadge"
import { statusLabel, updatedText } from "../components/document/documentWords"
import { GateFrame } from "../components/document/listParts"
import { FilterBar, FilterSelect, SearchField } from "../components/shell/FilterBar"
import { ListRow, ListRows, ListSection } from "../components/shell/ListParts"
import { ListPage } from "../components/shell/PageFrame"
import { PageHeader } from "../components/shell/PageHeader"
import { Chip } from "../components/ui/Chip"
import { EmptyState } from "../components/ui/EmptyState"
import { InlineNotice } from "../components/ui/InlineNotice"
import { LoadingState } from "../components/ui/LoadingState"
import { useDesigns } from "../hooks/useDesign"
import type { DesignPageItem, DesignStatus } from "../lib/design"
import { missionPath } from "../lib/mission"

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
  const { data, loading, error, refresh, updatedAt, refreshing } = useDesigns()
  const [search, setSearch] = useState("")
  const [status, setStatus] = useState("")
  const query = search.trim().toLowerCase()
  const filtering = query !== "" || status !== ""
  const all = data?.designs ?? []
  const shown = all.filter(design => matches(design, query) && (!status || design.status === status))
  return <ListPage header={<PageHeader title="Designs" updatedAt={updatedAt || undefined} onRefresh={() => void refresh()} refreshing={refreshing && !!data} />}>
    {loading && !data && <LoadingState label="Loading designs…" />}
    {error && <InlineNotice variant="error" className="mb-4">Could not load designs: {error}</InlineNotice>}
    {data && all.length === 0 && <EmptyState icon={Frame} title="No designs yet" fact="A design shows here when an agent submits one." />}
    {data && all.length > 0 && <div className="flex flex-col gap-8">
      <FilterBar label="Filter designs">
        <SearchField label="Search" name="designs" placeholder="Title or task, such as LEG-778" value={search} onChange={setSearch} />
        <FilterSelect label="Status" value={status} onChange={setStatus} options={STATUSES.map(s => ({ value: s, label: statusLabel(s) }))} />
      </FilterBar>
      {GROUPS.map(({ group, name, empty }) => {
        const rows = shown.filter(design => design.group === group)
        return <ListSection key={group} title={name} count={rows.length} tone={group === "waiting" ? "needs" : undefined} empty={filtering ? "No design matches." : empty}>
          {rows.length > 0 && <ListRows label={name}>{rows.map(design => <DesignRow key={design.design_id} design={design} origin={data.content_origin} />)}</ListRows>}
        </ListSection>
      })}
    </div>}
  </ListPage>
}

// DesignRow is one design: a link to it with its first frame's thumbnail,
// a link to its task, and the gate that waits on it, if any.
function DesignRow({ design, origin }: { design: DesignPageItem; origin: string }) {
  const updated = updatedText(design.updated_at)
  // The thumbnail comes from the content origin, like the frames.
  const thumbnail = design.thumbnail_url && origin ? origin + design.thumbnail_url : ""
  return <ListRow to={`/designs/${encodeURIComponent(design.design_id)}`} title={design.title || design.name} summary={design.summary || undefined}
    leading={thumbnail
      ? <img src={thumbnail} alt="" referrerPolicy="no-referrer" loading="lazy" className="h-14 w-20 rounded-md border border-lw-line bg-lw-raised object-cover object-top" />
      : <span aria-hidden="true" className="block h-14 w-20 rounded-md border border-lw-line bg-lw-raised" />}
    meta={<>
      <DesignStatusBadge status={design.status} />
      <span>Revision {design.revision}</span>
      {updated && <span>{updated}</span>}
    </>}
    trailing={<ArrowRight size={16} aria-hidden="true" />}
    footer={<>
      <div className="flex flex-wrap items-center gap-2 border-t border-lw-line px-4 py-2 text-xs text-lw-text-2">
        <Link to={missionPath(design.task_id)} className="min-w-0 break-words hover:text-lw-link">
          <span className="font-lw-mono">{design.task_key}</span>{design.task_title && <>{" "}<span className="text-lw-text">{design.task_title}</span></>}
        </Link>
        {design.task_archived && <Chip icon={Archive}>Archived</Chip>}
      </div>
      {design.gate && <GateFrame gate={design.gate} />}
    </>} />
}
