import type { DragEvent, MouseEvent } from "react"
import type { AgentInfo } from "./agentWire"
import type { TaskGroup } from "./agentTasks"
import { glanceSection, needsYouReason, stageLabel } from "./agentStage"
import { agentToolLabel, isAgentToolInForeground } from "./agentKind"
import { hookGateText } from "./agentManagedHooks"
import { shownWork, workWords } from "./cardWork"

// What the rows of the agent lists share: the sidebar's and the phone's.

// The type an agent being dragged to another group carries: the task ID of
// the agent, or of a task group's primary, which moves the whole task.
export const AGENT_DRAG_TYPE = "application/x-legato-agent"

export type AgentMenuHandler = (agent: AgentInfo, position: { x: number; y: number }) => void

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

// A right click opens the agent's menu, when the list offers one.
export function contextMenuHandler(agent: AgentInfo, onAgentContextMenu?: AgentMenuHandler) {
  return onAgentContextMenu ? (event: MouseEvent<HTMLElement>) => {
    event.preventDefault()
    onAgentContextMenu(agent, { x: event.clientX, y: event.clientY })
  } : undefined
}

// Dragging a row (or a task's header) to another group carries taskId.
export function dragHandlers(taskId: string, onDragStart?: (taskId: string) => void) {
  return {
    draggable: onDragStart ? true : undefined,
    onDragStart: onDragStart ? (event: DragEvent<HTMLElement>) => {
      event.dataTransfer?.setData(AGENT_DRAG_TYPE, taskId)
      if (event.dataTransfer) event.dataTransfer.effectAllowed = "move"
      onDragStart(taskId)
    } : undefined,
  }
}

// The name a task group's header goes by: "LEG-742, 2 agents, 1 needs you".
export function taskGroupName(group: TaskGroup): string {
  const needs = group.needsYou > 0 ? `, ${group.needsYou} need${group.needsYou === 1 ? "s" : ""} you` : ""
  return `${group.displayKey}, ${group.slots.length} agents${needs}`
}

// agentIdentity is how a list names the tool an agent runs and how Legato
// reaches it: "Claude · Work, Claude Code, native session".
export function agentIdentity(agent: Pick<AgentInfo, "agent_kind" | "engram" | "account" | "account_label" | "has_chimera_endpoint">): string {
  const tool = agentToolLabel(agent.agent_kind, agent.engram)
  const account = agent.account_label || agent.account
  const label = agent.agent_kind === "claude-code" && account ? account : tool
  const identity = label === tool ? label : `${label}, ${tool}`
  return `${identity}, ${agent.has_chimera_endpoint ? "native" : "terminal"} session`
}

// agentRowTitle is what a list row leaves out, as its tooltip: the task, the
// card a run works for, the stage and why, the work's state and why, a held
// stop, the tool, a foreground process other than the tool, and how full
// the context is. One fact a line.
export function agentRowTitle(agent: AgentInfo, contextShare?: number): string {
  const lines = [agent.task_title ? `${agent.task_id}: ${agent.task_title}` : agent.task_id]
  if (agent.run_card) lines.push(`For ${agent.run_card.key}: ${agent.run_card.title}`)
  const stage = stageLabel(agent.stage)
  if (stage) lines.push(agent.stage_reason ? `${stage}: ${agent.stage_reason}` : stage)
  const work = shownWork(agent.work)
  if (work) {
    const words = workWords(work)
    lines.push(words.why ? `${words.state}: ${words.why}` : words.state)
  }
  const gate = hookGateText(agent)
  if (gate) lines.push(`Working: ${gate}`)
  lines.push(agentIdentity(agent))
  if (agent.command && !isAgentToolInForeground(agent.agent_kind, agent.command)) lines.push(`Running ${agent.command}`)
  if (contextShare !== undefined) lines.push(`Context ${contextShare}% full`)
  return lines.join("\n")
}

// agentContextShare is how full an agent's context window is, 0 to 100,
// from the live reading when there is one, else the list's.
export function agentContextShare(agent: Pick<AgentInfo, "context_used" | "context_window">, live?: { share: number }): number | undefined {
  if (live) return live.share
  if (!agent.context_used || !agent.context_window) return undefined
  return Math.round((agent.context_used / agent.context_window) * 100)
}

// workDecisionWords is a work item's state and why when it waits on the
// operator ("Needs your review: #2379 waits only on you"); "" otherwise.
function workDecisionWords(work: AgentInfo["work"]): string {
  const shown = shownWork(work)
  if (shown?.lane !== "needs_you") return ""
  const words = workWords(shown)
  return words.why ? `${words.state}: ${words.why}` : words.state
}

// needsYouWords says what an agent needs of the operator: its work's
// decision when there is one, else why its glance says so; "" when nothing
// does.
export function needsYouWords(agent: AgentInfo): string {
  return workDecisionWords(agent.work) || needsYouReason(agent)
}

// groupNeedsWords says what a task needs of the operator: its pressing
// slot's need, named ("reviewer: Stopped on an error"), else its work's
// decision; "" for nothing.
export function groupNeedsWords(group: TaskGroup): string {
  if (group.needsYou > 0) {
    const label = group.slots.find((slot) => slot.agent === group.pressing)?.label ?? ""
    return `${label}: ${needsYouWords(group.pressing)}`
  }
  return workDecisionWords(group.work)
}

// taskGroupTitle is a task header's tooltip: the task, its work, and who
// needs the operator.
export function taskGroupTitle(group: TaskGroup): string {
  const lines = [group.title ? `${group.displayKey}: ${group.title}` : group.displayKey]
  const work = shownWork(group.work)
  if (work) {
    const words = workWords(work)
    lines.push(words.why ? `${words.state}: ${words.why}` : words.state)
  }
  const needs = groupNeedsWords(group)
  if (needs) lines.push(needs)
  return lines.join("\n")
}
