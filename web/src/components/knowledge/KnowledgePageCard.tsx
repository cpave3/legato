import { BookOpen } from "lucide-react"
import { Link } from "react-router-dom"
import type { KnowledgePageCall } from "../../lib/agentUi"
import { roomPagePath } from "../../lib/knowledgeRooms"

// pageTitle is a page path's file name without .md.
function pageTitle(path: string): string {
  const name = path.split("/").pop() ?? path
  return name.replace(/\.md$/i, "")
}

// KnowledgePageCard is a knowledge page an agent showed the operator
// (show_knowledge_page, LEG-1048): opening it opens the page in a room
// paired with that agent.
export function KnowledgePageCard({ call, agentId }: { call: KnowledgePageCall; agentId: string }) {
  const folder = call.path.includes("/") ? call.path.slice(0, call.path.lastIndexOf("/")) : ""
  return (
    <div className="mx-4 my-2 max-w-[min(520px,100%)] rounded-lg border border-lw-line bg-lw-surface p-3">
      <div className="flex items-start gap-3">
        <BookOpen size={18} aria-hidden="true" className="mt-0.5 shrink-0 text-lw-text-2" />
        <div className="min-w-0 flex-1">
          <p className="m-0 text-xs text-lw-text-2">Knowledge page{folder && <> · <span className="font-lw-mono">{folder}</span></>}</p>
          <p className="m-0 mt-0.5 break-words font-semibold text-lw-text">{pageTitle(call.path) || "A page"}</p>
          {call.note && <p className="m-0 mt-1 text-body-dense text-lw-text">{call.note}</p>}
        </div>
      </div>
      <div className="mt-3 flex justify-end">
        {call.state === "shown"
          ? <Link to={`${roomPagePath(call.path)}?agent=${encodeURIComponent(agentId)}`}
            className="inline-flex min-h-9 items-center rounded-md bg-lw-accent px-3 text-xs font-medium text-[var(--theme-canvas,white)] hover:brightness-110">Open in room</Link>
          : <span className="text-xs text-lw-text-2">Showing the page…</span>}
      </div>
    </div>
  )
}
