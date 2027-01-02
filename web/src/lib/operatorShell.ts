import { apiFetch } from "./api"
import type { AgentInfo } from "./agentWire"
import { okJSON } from "./responseBody"

// The operator's own shell beside a card's agents (LEG-1112): a login shell
// in the folder an agent works in, in the card's shell slot. It is not an
// agent, so nothing it does says the card needs you.

export const shellSlot = "shell"

export function isOperatorShell(agent: Pick<AgentInfo, "slot">): boolean {
  return agent.slot === shellSlot
}

// Why an agent's shell cannot be opened, or "" when it can.
export function shellUnavailable(agent: Pick<AgentInfo, "working_dir">): string {
  return agent.working_dir ? "" : "This agent has no working folder recorded"
}

export interface OpenedShell {
  agent_id: string
  task_id: string
  tmux_session: string
  working_dir: string
  // The shell was open already: this is it.
  existing: boolean
}

// openShell opens the shell of the card agentId works on, in that agent's
// folder, or finds the one open already.
export async function openShell(baseUrl: string, agentId: string): Promise<OpenedShell> {
  return okJSON<OpenedShell>(await apiFetch(baseUrl, `/api/agents/${encodeURIComponent(agentId)}/shell`, { method: "POST" }))
}

// closeShell ends the card's shell; its agents keep running.
export async function closeShell(baseUrl: string, agentId: string): Promise<void> {
  await okJSON<unknown>(await apiFetch(baseUrl, `/api/agents/${encodeURIComponent(agentId)}/shell`, { method: "DELETE" }))
}
