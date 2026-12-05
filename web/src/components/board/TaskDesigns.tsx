import { Link } from "react-router-dom"
import type { DesignList, DesignListItem } from "../../lib/design"
import { DesignStatusBadge } from "../design/DesignStatusBadge"

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`

function DesignRow({ design, origin }: { design: DesignListItem; origin: string }) {
  // The thumbnail comes from the content origin, like the frames.
  const thumbnail = design.thumbnail_url && origin ? origin + design.thumbnail_url : ""
  const open = design.open_comments > 0 ? ` · ${plural(design.open_comments, "open comment", "open comments")}` : ""
  return (
    <Link to={`/designs/${encodeURIComponent(design.design_id)}`} className="flex gap-3 rounded border border-lw-line bg-lw-surface p-3 text-sm text-lw-text no-underline hover:bg-lw-raised">
      {thumbnail && <img src={thumbnail} alt="" referrerPolicy="no-referrer" className="h-14 w-20 shrink-0 rounded border border-lw-line bg-lw-ground object-cover object-top" />}
      <span className="min-w-0 flex-1">
        <span className="flex flex-wrap items-center gap-2"><b className="text-lw-link">{design.title || design.name}</b><DesignStatusBadge status={design.status} /></span>
        <span className="mt-1 block text-xs text-lw-text-2"><span className="font-lw-mono">{design.name}</span> · revision {design.revision} · {plural(design.frames, "frame", "frames")}{open}</span>
        {design.summary && <span className="mt-1 block text-xs text-lw-text-2">{design.summary}</span>}
      </span>
    </Link>
  )
}

// A task's designs, in its detail panel's Designs tab.
export function TaskDesigns({ list }: { list: DesignList }) {
  if (list.designs.length === 0) return <p className="py-4 text-center text-xs text-lw-text-2">No designs</p>
  return <div className="space-y-2">{list.designs.map(design => <DesignRow key={design.design_id} design={design} origin={list.content_origin} />)}</div>
}
