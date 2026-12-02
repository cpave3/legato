import { useCallback } from "react"
import { useServer } from "../../hooks/useServer"
import { useToast } from "../../hooks/useToast"
import { apiFetch, toggleAgentNotify } from "../../lib/api"
import type { AgentInfo } from "../../lib/agentWire"
import { hostNetworkSwitchLabel, reloadAgent, restartOnAccount, sandboxSwitchLabel, setAgentHostNetwork, switchAgentSandbox, type SandboxSwitch } from "../../lib/agentReload"
import { canMoveAgentAccount } from "../../lib/claudeAccounts"
import { useAccountMove } from "../useAccountMove"
import { killQuestion } from "../../lib/killQuestion"
import { useConfirm, type ConfirmOptions } from "../ui/useConfirm"

// What is asked before an agent is reloaded: nothing, unless it is at work,
// as its turn is then stopped.
function reloadQuestion(agent: AgentInfo, title: string): ConfirmOptions | null {
  if (agent.activity !== "working" && agent.activity !== "background") return null
  return {
    title,
    message: "This agent is at work. Reload it anyway? The current turn is stopped.",
    confirmLabel: "Reload anyway",
    destructive: true,
  }
}

// What is asked before an agent's containers get or lose the host network.
// Always asked, as the change is a weaker wall or loses the containers.
function hostNetworkQuestion(title: string, on: boolean): ConfirmOptions {
  return {
    title,
    message: on
      ? "Its containers may then use the host's network and reach what this machine reaches, Legato's own local services included. The agent is reloaded, and its containers are removed: it starts them again."
      : "The agent is reloaded, and its containers are removed: it starts them again without the host network.",
    confirmLabel: "Reload",
    destructive: on,
  }
}

// What can be done to an agent by name, whether or not it is the one in view:
// each asks first where it must, says what came of it, and reads the agents
// again. Render confirmDialog and accountDialog once.
export function useAgentActions(fetchAgents: () => Promise<void>, dockerInSandbox: boolean) {
  const { baseUrl } = useServer()
  const { addToast } = useToast()
  const { confirm, dialog: confirmDialog } = useConfirm()
  const { accountsFor, ask: askAccount, dialog: accountDialog } = useAccountMove()

  const kill = useCallback(async (taskId: string, role?: string) => {
    if (!await confirm(killQuestion(role))) return
    localStorage.removeItem(`legato:draft:${taskId}`)
    try {
      const response = await apiFetch(baseUrl, "/api/agents/kill", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ task_id: taskId }),
      })
      if (!response.ok) {
        throw new Error((await response.text()).trim() || "Failed to kill agent")
      }
    } catch (error) {
      addToast(error instanceof Error ? error.message : "Failed to kill agent", "error")
    }
  }, [baseUrl, addToast, confirm])

  // Runs a reload, which answers what to say once it is done.
  const reloadWith = useCallback(async (question: ConfirmOptions | null, run: () => Promise<string>) => {
    if (question && !await confirm(question)) return
    try {
      addToast(await run(), "success")
    } catch (error) {
      addToast(error instanceof Error ? error.message : "The agent could not be reloaded", "error")
    }
    await fetchAgents()
  }, [addToast, confirm, fetchAgents])

  // Stops an agent and starts it again, resuming its conversation, so it
  // reads its MCP servers, plugins and hooks afresh.
  const reload = useCallback((agent: AgentInfo) => reloadWith(reloadQuestion(agent, "Reload agent"), async () => {
    await reloadAgent(baseUrl, agent.task_id)
    return `Reloaded ${agent.task_id}`
  }), [baseUrl, reloadWith])

  // Reloads an agent out of the sandbox, or back into it, resuming its
  // conversation: the TUI's U.
  const sandboxSwitchOf = useCallback((agent: AgentInfo | undefined): SandboxSwitch | undefined => {
    const label = sandboxSwitchLabel(agent)
    if (!agent || !label) return undefined
    return {
      label,
      onSelect: () => {
        void reloadWith(reloadQuestion(agent, label), async () => {
          const sandboxed = await switchAgentSandbox(baseUrl, agent.task_id)
          return `Reloaded ${agent.task_id} ${sandboxed ? "in the sandbox" : "without the sandbox"}`
        })
      },
    }
  }, [baseUrl, reloadWith])

  // Reloads a sandboxed agent with or without the host network for its
  // containers, in a new run: its containers go with the old one.
  const hostNetworkSwitchOf = useCallback((agent: AgentInfo | undefined): SandboxSwitch | undefined => {
    const label = hostNetworkSwitchLabel(agent, dockerInSandbox)
    if (!agent || !label) return undefined
    const on = !agent.docker_host_network
    return {
      label,
      onSelect: () => {
        void reloadWith(hostNetworkQuestion(label, on), async () => {
          await setAgentHostNetwork(baseUrl, agent.task_id, on)
          return `Reloaded ${agent.task_id} ${on ? "with" : "without"} the host network for its containers`
        })
      },
    }
  }, [baseUrl, reloadWith, dockerInSandbox])

  // Reloads a Claude Code agent on another Claude account, its conversation
  // copied there: for when the account it is on is out of usage.
  const accountMoveOf = useCallback((agent: AgentInfo | undefined): SandboxSwitch | undefined => {
    if (!agent || !canMoveAgentAccount(agent) || accountsFor(agent.account ?? "").length === 0) return undefined
    return {
      label: "Resume on account…",
      onSelect: () => {
        void (async () => {
          const question = reloadQuestion(agent, "Resume on another account")
          if (question && !await confirm(question)) return
          askAccount({
            verb: "Resume",
            current: agent.account ?? "",
            move: async (account) => { await restartOnAccount(baseUrl, agent.task_id, account) },
            onMoved: (label) => {
              addToast(`Resumed ${agent.task_id} on ${label}`, "success")
              void fetchAgents()
            },
          })
        })()
      },
    }
  }, [accountsFor, askAccount, addToast, baseUrl, confirm, fetchAgents])

  // Moves an agent to its native panel or back to its terminal, or throws
  // why it could not.
  const switchPanel = useCallback(async (taskId: string, route: string, failure: string) => {
    const response = await apiFetch(baseUrl, `/api/agents/${encodeURIComponent(taskId)}/chimera/${route}`, { method: "POST" })
    if (!response.ok) throw new Error((await response.text()).trim() || failure)
    await fetchAgents()
  }, [baseUrl, fetchAgents])
  const upgrade = useCallback((taskId: string) => switchPanel(taskId, "discover", "Could not upgrade the agent to the native panel"), [switchPanel])
  const downgrade = useCallback((taskId: string) => switchPanel(taskId, "downgrade", "Could not downgrade the agent to tmux"), [switchPanel])

  const toggleNotify = useCallback(async (agent: AgentInfo) => {
    try {
      await toggleAgentNotify(baseUrl, agent.task_id, !agent.notify_enabled)
      fetchAgents()
    } catch {
      // ignore
    }
  }, [baseUrl, fetchAgents])

  return { kill, reload, sandboxSwitchOf, hostNetworkSwitchOf, accountMoveOf, upgrade, downgrade, toggleNotify, confirmDialog, accountDialog }
}

export type AgentActions = ReturnType<typeof useAgentActions>
