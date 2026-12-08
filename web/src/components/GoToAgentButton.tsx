import { Link } from "react-router-dom"
import { Bot } from "lucide-react"
import { useSubjectAgent } from "../hooks/useRunningAgent"
import type { AgentSubject } from "../lib/subjectAgent"
import { Button } from "./ui/Button"

/**
 * Go to agent (LEG-799): the way back from an item's page (a plan, a design,
 * a review, a brief, a run, a work item) to the agent behind it. It is the
 * first of the page header's actions. It leads to the subject's live agent;
 * once that agent has ended it stays, disabled, as Agent ended; and it is not
 * there when the subject has no agent, or several and none is its own.
 */
export function GoToAgentButton({ agentId, taskId, fallbackTaskId }: AgentSubject) {
  const { live, ended, loading } = useSubjectAgent({ agentId, taskId, fallbackTaskId })
  if (loading) return null
  if (live) {
    const slot = live.slot && live.slot !== "main" ? `, in its ${live.slot} slot` : ""
    return (
      <Button asChild variant="outline" size="sm">
        <Link to={`/agents?task=${encodeURIComponent(live.task_id)}`} title={`Go to agent: ${live.task_title || live.task_id}${slot}`}>
          <Bot size={14} aria-hidden="true" />
          Go to agent
        </Link>
      </Button>
    )
  }
  if (ended) {
    return <Button variant="outline" size="sm" disabled><Bot size={14} aria-hidden="true" />Agent ended</Button>
  }
  return null
}
