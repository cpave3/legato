import { Link } from "react-router-dom"
import { ExternalLink } from "lucide-react"
import { Chip } from "../ui/Chip"
import { ago } from "../../lib/reviewQueueGroups"
import type { TaskKnowledgePage, TaskKnowledgeWrite } from "../../lib/task-activity"
import { roomPagePath } from "../../lib/knowledgeRooms"

/** The knowledge pages a task's agents and runs wrote, the page last
 * written first, each with its writes, a link that opens it in a room
 * paired with the task's agent, and one that opens it in Obsidian, while it
 * is still where it was written. */
export function TaskKnowledge({ pages, taskId }: { pages: TaskKnowledgePage[]; taskId?: string }) {
  return (
    <div className="space-y-2">
      {pages.map((page, index) => (
        <article key={`${index}:${page.path}`} className="rounded-lg border border-lw-line bg-lw-ground p-3">
          <header className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <span className="min-w-0 break-all text-sm font-medium text-lw-text">{page.path}</span>
            {page.gone && <Chip tone="idle">Moved or deleted</Chip>}
            {!page.gone && (
              <Link to={roomPagePath(page.path) + (taskId ? `?agent=${encodeURIComponent(taskId)}` : "")} className="ml-auto inline-flex min-h-6 items-center gap-1 text-xs text-lw-link underline">Open in room</Link>
            )}
            {!page.gone && page.url && (
              <a href={page.url} className="inline-flex min-h-6 items-center gap-1 text-xs text-lw-link underline">
                <ExternalLink aria-hidden="true" size={12} />Open in Obsidian
              </a>
            )}
          </header>
          <ul className="mt-2 space-y-1">
            {page.writes.map((write, i) => (
              <li key={i} className="text-xs text-lw-text-2">
                {write.kind} · <time dateTime={write.at} title={new Date(write.at).toLocaleString()}>{ago(write.at)}</time> · <Who write={write} />
              </li>
            ))}
          </ul>
        </article>
      ))}
    </div>
  )
}

// Who wrote: the agent tool, the run and its step, both, or Legato when the
// write names neither.
function Who({ write }: { write: TaskKnowledgeWrite }) {
  const run = write.run_id && (
    <>
      <Link to={`/workflows/runs/${write.run_id}`} className="text-lw-link underline">run <span className="font-lw-mono">{write.run_id}</span></Link> · step {write.step_id}
    </>
  )
  if (write.agent_tool && run) return <>{write.agent_tool} · {run}</>
  return <>{write.agent_tool || run || "Legato"}</>
}
