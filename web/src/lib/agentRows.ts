import type { DragEvent, MouseEvent } from "react"
import type { AgentInfo } from "./agentWire"
import type { TaskGroup } from "./agentTasks"
import { formatAgentTime, stateSeconds } from "./agentList"
import { glanceSection, needsYouReason } from "./agentStage"
import { useReeveName } from "./reeveName"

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

// useCollapsedReason is what a collapsed task's header says of its pressing
// slot when it needs the operator: "✕ reviewer: error · 4m", "◆ main ·
// Waiting for your answer"; null when nothing presses.
export function useCollapsedReason(group: TaskGroup): { text: string; tone: string } | null {
  const reeve = useReeveName()
  const pressing = group.pressing
  if (glanceSection(pressing) !== "needs-you") return null
  const label = group.slots.find((slot) => slot.agent === pressing)?.label ?? ""
  if (pressing.activity === "error") {
    const time = formatAgentTime(stateSeconds(pressing))
    return { text: `✕ ${label}: error${time ? ` · ${time}` : ""}`, tone: "text-lw-error" }
  }
  return { text: `◆ ${label} · ${needsYouReason(pressing, reeve)}`, tone: "text-lw-needs" }
}

// The name a task group's header goes by: "LEG-742, 2 agents, 1 needs you".
export function taskGroupName(group: TaskGroup): string {
  const needs = group.needsYou > 0 ? `, ${group.needsYou} need${group.needsYou === 1 ? "s" : ""} you` : ""
  return `${group.displayKey}, ${group.slots.length} agents${needs}`
}
