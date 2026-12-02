import type { AgentInfo } from "../lib/agentWire"
import { agentDotTone } from "../lib/agentRows"
import { cn } from "../lib/utils"

// AgentDot is an agent's state as an 8px dot.
export function AgentDot({ agent, className }: { agent: Pick<AgentInfo, "activity" | "glance" | "status">; className?: string }) {
  const { tone, title } = agentDotTone(agent)
  return <span data-testid="agent-dot" title={title} className={cn("inline-flex size-2 shrink-0 rounded-full", tone, className)} />
}
