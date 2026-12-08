import type { AgentInfo } from "./agentWire"

// A page's subject, as the agent it leads back to (LEG-799): the agent the
// page is about when there is one (a brief's author, a run's step agent),
// the task its object belongs to, and a second task to try after it (a
// run's card).
export interface AgentSubject {
  agentId?: string
  taskId?: string
  fallbackTaskId?: string
}

// What a subject leads to: its live agent, else the agent that has ended in
// its place, and every live agent tied to its task.
export interface SubjectAgent {
  live: AgentInfo | null
  ended: AgentInfo | null
  related: AgentInfo[]
}

// tiedTo says an agent works on a task: as its own (the main slot), in one
// of its card's named slots, or for it (its attribution), as the server's
// ?task= filter reads it.
function tiedTo(agent: AgentInfo, taskId: string): boolean {
  return agent.task_id === taskId || agent.card_task_id === taskId || agent.attribution_task_id === taskId
}

// taskAgent is the agent a task leads to among some agents: its main slot,
// else the one agent tied to it.
function taskAgent(agents: AgentInfo[], taskId: string): AgentInfo | undefined {
  const main = agents.find(agent => agent.task_id === taskId)
  if (main) return main
  const tied = agents.filter(agent => tiedTo(agent, taskId))
  return tied.length === 1 ? tied[0] : undefined
}

// pick is the first agent the subject leads to among some agents: the one
// it names, then its task's, then its fallback task's.
function pick(agents: AgentInfo[], subject: AgentSubject): AgentInfo | null {
  const named = subject.agentId ? agents.find(agent => agent.task_id === subject.agentId) : undefined
  return named
    ?? (subject.taskId ? taskAgent(agents, subject.taskId) : undefined)
    ?? (subject.fallbackTaskId ? taskAgent(agents, subject.fallbackTaskId) : undefined)
    ?? null
}

// subjectAgent resolves a page's subject to the agent a Go to agent button
// leads to. A live agent (status running: working, waiting or in the
// background) anywhere along the subject wins over an ended one.
export function subjectAgent(agents: AgentInfo[], subject: AgentSubject): SubjectAgent {
  const live = agents.filter(agent => agent.status === "running")
  const found = pick(live, subject)
  return {
    live: found,
    ended: found ? null : pick(agents.filter(agent => agent.status !== "running"), subject),
    related: subject.taskId ? live.filter(agent => tiedTo(agent, subject.taskId!)) : [],
  }
}
