import type { AgentInfo } from "../lib/agentWire"
import { glanceSection } from "../lib/agentStage"
import { cn } from "../lib/utils"

// The tone and word of an agent's dot: error, what needs the operator, at
// work, finished, else nothing going on.
export function agentDotTone(agent: Pick<AgentInfo, "activity" | "glance" | "status">): { tone: string; title: string } {
  if (agent.activity === "error") return { tone: "bg-lw-error", title: "Error" }
  switch (glanceSection(agent)) {
    case "needs-you":
      return { tone: "bg-lw-needs", title: "Needs you" }
    case "working":
      return { tone: "bg-lw-live", title: agent.activity === "background" ? "Background work running" : "Working" }
    case "finished":
      return { tone: "bg-lw-done", title: "Finished" }
    case "ended":
      return { tone: "bg-[var(--theme-border,#4a4955)]", title: "Ended" }
    default:
      return { tone: "bg-[var(--theme-border,#4a4955)]", title: "Idle" }
  }
}

// AgentDot is an agent's state as an 8px dot.
export function AgentDot({ agent, className }: { agent: Pick<AgentInfo, "activity" | "glance" | "status">; className?: string }) {
  const { tone, title } = agentDotTone(agent)
  return <span data-testid="agent-dot" title={title} className={cn("inline-flex size-2 shrink-0 rounded-full", tone, className)} />
}
