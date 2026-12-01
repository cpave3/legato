import { Link } from "react-router-dom"
import { agentKindLabel } from "../../../lib/agentKind"
import { age, clock } from "../../../lib/mission"
import type { WorkItemAgent, WorkItemView } from "../../../lib/workItem"
import { cn } from "../../../lib/utils"
import { MainSection, Row, Rows, textLink } from "./parts"

const activities: Record<string, string> = { working: "working", waiting: "waiting", background: "in background", error: "error", "": "idle", idle: "idle" }

// doing is what an agent does and since when, or when it ended.
function doing(agent: WorkItemAgent, now: number): string {
  if (!agent.agent_id && agent.ended_at) return `ended ${clock(agent.ended_at, now)}`
  const word = agent.status === "running" ? activities[agent.activity ?? ""] ?? agent.activity! : agent.status
  const since = age(agent.since, now)
  return since ? `${word} ${since}` : word
}

const title = (role: string) => role.charAt(0).toUpperCase() + role.slice(1)

function AgentRow({ agent, item, now }: { agent: WorkItemAgent; item: WorkItemView; now: number }) {
  const own = agent.task_id === item.task_id ? item.key : item.cards[agent.task_id]?.key
  const name = <>{own && <span className="font-lw-mono text-xs">{own} </span>}{agentKindLabel(agent.kind)}</>
  return (
    <Row className="grid grid-cols-[5.5rem_minmax(0,1fr)_auto]">
      <span className="text-lw-text-2">{title(agent.role)}</span>
      <span className="min-w-0 break-words">
        {agent.agent_id ? <Link to={`/agents?task=${encodeURIComponent(agent.agent_id)}`} className={textLink}>{name}</Link> : name}
        {!!agent.earlier && <span className="text-xs text-lw-text-2"> · {agent.earlier} before</span>}
      </span>
      <span className={cn("text-xs", agent.status === "running" && agent.activity === "working" ? "text-lw-live" : "text-lw-text-2")}>{doing(agent, now)}</span>
    </Row>
  )
}

// Agents are an item's agents by role, those that run first.
export function Agents({ item, now }: { item: WorkItemView; now: number }) {
  if (!item.agents.length) return null
  return (
    <MainSection id="agents" title="Agents">
      <Rows rows={item.agents} render={(agent) => <AgentRow key={agent.execution_id} agent={agent} item={item} now={now} />} />
    </MainSection>
  )
}
