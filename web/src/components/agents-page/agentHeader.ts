import { formatAgentTime, stateSeconds } from "../../lib/agentList"
import type { AgentInfo } from "../../lib/agentWire"
import { reeveBrief } from "../../lib/reeve"
import type { AgentChatState } from "../AgentChatHeader"
import type { AgentStageInfo } from "../AgentStageChip"

// The state the header of a terminal session shows: what its hooks report.
export function terminalHeaderState(activity: string): AgentChatState {
  switch (activity) {
    case "waiting":
      return "needs-you"
    case "working":
      return "running"
    case "background":
      return "background"
    case "error":
      return "error"
    default:
      return "idle"
  }
}

// What an agent's chat header shows of its stage; none for the Reeve, which
// has no stage.
export function stageInfo(agent: AgentInfo): AgentStageInfo | undefined {
  if (agent.reeve) return undefined
  return { agentId: agent.task_id, stage: agent.stage, reason: agent.stage_reason, source: agent.stage_source }
}

// How long the agent has been in its state.
export function stateTime(agent: AgentInfo): string {
  return formatAgentTime(stateSeconds(agent))
}

// What Ask the Reeve says of an agent; the Reeve is not asked about itself.
export function askReeveAbout(agent: AgentInfo): string | undefined {
  if (agent.reeve) return undefined
  return reeveBrief({
    what: `the agent “${agent.task_title || agent.task_id}”, which waits for the operator`,
    ids: { task: agent.task_id, "agent tool": agent.agent_kind },
  })
}

// What an agent's native panel shows of the agent itself, wherever it is.
export function nativePanelFacts(agent: AgentInfo) {
  return {
    agentId: agent.task_id,
    openItems: agent.open_items,
    stage: stageInfo(agent),
    reeve: agent.reeve,
    sandboxed: agent.sandboxed,
    agentKind: agent.agent_kind,
    engram: agent.engram,
    title: agent.task_title,
    activity: agent.activity,
    stateTime: stateTime(agent),
    hookGate: agent.hook_gate,
    backgroundShells: agent.background_shells,
    backgroundJobs: agent.background_jobs,
    work: agent.work,
  }
}
