import type { AgentInfo } from "./agentWire"
import { glanceLabels, type GlanceSection } from "./agentStage"

export const sectionLabels: Record<GlanceSection, string> = glanceLabels

// The time that goes with what an agent is doing: how long it has worked,
// waited, or been in error.
export function stateSeconds(agent: AgentInfo): number {
  switch (agent.activity) {
    case "waiting":
      return agent.waiting_seconds
    case "error":
      return agent.error_seconds
    default:
      return agent.working_seconds
  }
}

export function formatAgentTime(seconds: number): string {
  if (seconds < 60) return seconds > 0 ? "<1m" : ""
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return `${minutes}m`
  return `${Math.floor(minutes / 60)}h ${minutes % 60}m`
}
