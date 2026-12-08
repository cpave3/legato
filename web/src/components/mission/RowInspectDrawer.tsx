import { Link } from "react-router-dom"
import { ArrowRightCircle } from "lucide-react"
import { useWorkItem } from "../../hooks/useWorkItems"
import { agentKindLabel } from "../../lib/agentKind"
import { drawerAgent, missionPath } from "../../lib/mission"
import type { WorkItem } from "../../lib/workItems"
import { Button } from "../ui/Button"

// RowInspectDrawer opens inline under a Mission row to surface its live agent
// (LEG-799), pull request checks, and conditions without leaving the list.
// It fetches GET /api/work-items/{task_id} lazily only while mounted.
export function RowInspectDrawer({ item }: { item: WorkItem }) {
  const query = useWorkItem(item.task_id)
  const detail = query.data
  const resolved = detail ? drawerAgent(detail.agents) : null
  const pr = detail?.prs[0]
  const morePRs = (detail?.prs.length ?? 0) - 1

  return (
    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-t border-lw-line bg-lw-ground px-4 py-2.5 text-xs text-lw-text-2 @xl:pl-11">
      <div className="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-1">
        {query.isPending && !detail && <span role="status">Reading details…</span>}
        {query.isError && !detail && <span role="alert" className="text-lw-error">Could not read details: {query.error.message}</span>}
        {detail && resolved?.state === "live" && (
          <span>
            Agent:{" "}
            <span className="font-medium text-lw-text">
              {agentKindLabel(resolved.agent.kind)}{resolved.agent.activity ? ` (${resolved.agent.activity})` : ""}
            </span>
          </span>
        )}
        {detail && resolved?.state === "ended" && (
          <span>Agent: <span className="font-medium text-lw-text">{agentKindLabel(resolved.agent.kind)} (ended)</span></span>
        )}
        {pr && (
          <span>
            PR:{" "}
            <a href={pr.url} target="_blank" rel="noopener noreferrer" className="font-lw-mono text-lw-link hover:underline">
              {pr.repo}#{pr.number}
            </a>
            {morePRs > 0 && <span className="ml-1">+{morePRs}</span>}
            {(pr.status.headline || pr.status.verdict) && (
              <span className="ml-2 text-lw-text">{pr.status.headline || pr.status.verdict}</span>
            )}
          </span>
        )}
        {!!item.conditions?.length && (
          <span>
            Waits for: <span className="text-lw-text">{item.conditions.map((c) => c.label || c.target).join(", ")}</span>
          </span>
        )}
        {item.unblocks.count > 0 && (
          <span>
            Unblocks:{" "}
            <span className="font-lw-mono text-lw-text">{item.unblocks.items.map((each) => each.key).join(", ")}</span>
          </span>
        )}
      </div>

      <div className="flex flex-wrap items-center gap-2">
        {resolved?.state === "live" && resolved.agent.agent_id && (
          <Button asChild variant="outline" size="sm" className="max-md:min-h-11">
            <Link to={`/agents?task=${encodeURIComponent(resolved.agent.agent_id)}`} className="no-underline">
              <ArrowRightCircle size={14} aria-hidden="true" />
              Go to agent
            </Link>
          </Button>
        )}
        {resolved?.state === "ended" && (
          <Button variant="outline" size="sm" className="max-md:min-h-11" disabled>
            Agent ended
          </Button>
        )}
        <Button asChild variant="ghost" size="sm" className="max-md:min-h-11">
          <Link to={missionPath(item.task_id)} className="no-underline">
            Open work item
          </Link>
        </Button>
      </div>
    </div>
  )
}
