import { Link } from "react-router-dom"
import { useWorkItem } from "../../hooks/useWorkItems"
import { agentKindLabel } from "../../lib/agentKind"
import { missionPath } from "../../lib/mission"
import { pullText } from "../../lib/pullStatus"
import type { WorkItemAgent } from "../../lib/workItem"
import type { WorkItem } from "../../lib/workItems"
import { GoToAgentButton } from "../GoToAgentButton"
import { Button } from "../ui/Button"

function agentSummary(agent: WorkItemAgent): string {
  const kind = agentKindLabel(agent.kind)
  if (agent.status === "running") return agent.activity ? `${kind} (${agent.activity})` : kind
  if (agent.status === "interrupted") return `${kind} (interrupted)`
  if (agent.ended_at) return `${kind} (ended)`
  return `${kind} (${agent.status})`
}

// RowInspectDrawer opens inline under a Mission row to surface the shared
// GoToAgentButton (LEG-799), pull request status, and conditions without
// leaving the list. It reads GET /api/work-items/{task_id} lazily while mounted.
export function RowInspectDrawer({ item }: { item: WorkItem }) {
  const query = useWorkItem(item.task_id)
  const detail = query.data
  const leadAgent = detail?.agents[0]
  const pr = detail?.prs[0]
  const prSummary = pr ? pullText(pr.status) : ""
  const morePRs = (detail?.prs.length ?? 0) - 1

  return (
    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-t border-lw-line bg-lw-ground px-4 py-2.5 text-xs text-lw-text-2 @xl:pl-11">
      <div className="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-1">
        {query.isPending && !detail && <span role="status">Reading details…</span>}
        {query.isError && !detail && <span role="alert" className="text-lw-error">Could not read details: {query.error.message}</span>}
        {leadAgent && (
          <span>
            Agent: <span className="font-medium text-lw-text">{agentSummary(leadAgent)}</span>
          </span>
        )}
        {pr && (
          <span>
            PR:{" "}
            <a href={pr.url} target="_blank" rel="noopener noreferrer" className="font-lw-mono text-lw-link hover:underline">
              {pr.repo}#{pr.number}
            </a>
            {morePRs > 0 && <span className="ml-1">+{morePRs}</span>}
            {prSummary && <span className="ml-2 text-lw-text">{prSummary}</span>}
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
        <GoToAgentButton taskId={item.task_id} />
        <Button asChild variant="ghost" size="sm" className="max-md:min-h-11">
          <Link to={missionPath(item.task_id)} className="no-underline">
            Open work item
          </Link>
        </Button>
      </div>
    </div>
  )
}
