import type { AgentInfo } from "./agentWire"
import { apiFetch } from "./api"

// Whether an agent can be reloaded: stopped and started again with its agent
// tool, directory and resources, resuming its conversation, so it reads its
// MCP servers, plugins and hooks afresh. A swarm starts its own agents, so
// theirs are not offered, nor a named slot's (a reviewer's), which Legato
// starts with what its work needs; a workflow's agent reloads on its step.
export function canReloadAgent(agent: AgentInfo | undefined): boolean {
  if (!agent || agent.status !== "running") return false
  if (agent.slot && agent.slot !== "main") return false
  return !(agent.role || agent.parent_task_id || agent.subtask_id)
}

// The menu entry that reloads an agent on the other side of the sandbox, as
// the TUI's U does, or undefined when it is not offered: the agent cannot be
// reloaded, or the sandbox is off (neither sandboxed nor opted out of it).
export function sandboxSwitchLabel(agent: AgentInfo | undefined): string | undefined {
  if (!canReloadAgent(agent)) return undefined
  if (agent?.sandboxed) return "Reload without sandbox"
  if (agent?.unsandboxed) return "Reload in sandbox"
  return undefined
}

// The menu entry that reloads a sandboxed agent with or without the host
// network for its containers, or undefined when it is not offered: the
// agent cannot be reloaded, runs outside the sandbox, is the Reeve, or there
// is no Docker in the sandbox. A workflow's agent is never given it (the
// server refuses), so only taking it away is offered there.
export function hostNetworkSwitchLabel(agent: AgentInfo | undefined, dockerInSandbox: boolean): string | undefined {
  if (!dockerInSandbox || !canReloadAgent(agent) || !agent?.sandboxed || agent.reeve) return undefined
  if (agent.docker_host_network) return "Reload without host network"
  if (agent.workflow_run_id || agent.execution_kind === "workflow_agent") return undefined
  return "Reload with host network"
}

// A menu entry that reloads an agent on the other side of the sandbox.
export interface SandboxSwitch {
  label: string
  onSelect: () => void
}

// Reloads the running agent of a task. Fails with the server's reason when
// it cannot, in which case the agent is left running.
export async function reloadAgent(baseUrl: string, taskId: string): Promise<void> {
  await restart(baseUrl, taskId)
}

// Reloads the running agent of a task out of the sandbox when it ran in it,
// and in it when it ran outside, resuming its conversation. Resolves to
// whether it now runs in the sandbox.
export async function switchAgentSandbox(baseUrl: string, taskId: string): Promise<boolean> {
  const answer = await restart(baseUrl, taskId, { switch_sandbox: true })
  return answer.sandboxed === true
}

// Reloads the running agent of a task in a new run whose containers may, or
// may not, use the host's network, resuming its conversation. Its
// containers from before are removed with the old run.
export async function setAgentHostNetwork(baseUrl: string, taskId: string, on: boolean): Promise<void> {
  await restart(baseUrl, taskId, { docker_host_network: on })
}

// Reloads the running agent of a task on another Claude account: its
// conversation is copied to that account and resumed there. Resolves to the
// account's label.
export async function restartOnAccount(baseUrl: string, taskId: string, account: string): Promise<string> {
  const answer = await restart(baseUrl, taskId, { account })
  return answer.account_label ?? account
}

async function restart(baseUrl: string, taskId: string, body?: { switch_sandbox: boolean } | { docker_host_network: boolean } | { account: string }): Promise<{ sandboxed?: boolean; account_label?: string }> {
  const response = await apiFetch(baseUrl, `/api/agents/${encodeURIComponent(taskId)}/restart`, {
    method: "POST",
    ...(body ? { headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) } : {}),
  })
  const text = await response.text()
  if (response.ok) {
    try {
      return JSON.parse(text) as { sandboxed?: boolean; account_label?: string }
    } catch { // codeeval-ignore lost-errors/error-to-success: a reload that succeeded with an empty body (nothing to say) is still a success
      return {}
    }
  }
  let reason = text.trim()
  try {
    reason = (JSON.parse(text) as { error?: string }).error ?? reason
  } catch { // codeeval-ignore lost-errors/empty-handler: a refusal that is not JSON is the reason itself, which is thrown
    // Not JSON: the text is the reason.
  }
  throw new Error(reason || "The agent could not be reloaded")
}
