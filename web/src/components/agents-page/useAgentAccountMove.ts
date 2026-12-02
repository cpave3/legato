import { useCallback } from "react"
import { useServer } from "../../hooks/useServer"
import { useToast } from "../../hooks/useToast"
import type { AgentInfo } from "../../lib/agentWire"
import { restartOnAccount, type SandboxSwitch } from "../../lib/agentReload"
import { canMoveAgentAccount } from "../../lib/claudeAccounts"
import { useAccountMove } from "../useAccountMove"
import type { ConfirmOptions } from "../ui/useConfirm"

// What is asked before an agent is reloaded: nothing, unless it is at work,
// as its turn is then stopped.
export function reloadQuestion(agent: AgentInfo, title: string): ConfirmOptions | null {
  if (agent.activity !== "working" && agent.activity !== "background") return null
  return {
    title,
    message: "This agent is at work. Reload it anyway? The current turn is stopped.",
    confirmLabel: "Reload anyway",
    destructive: true,
  }
}

// useAgentAccountMove is the menu entry that reloads a Claude Code agent on
// another Claude account, its conversation copied there, for when the
// account it is on is out of usage; and the picker it opens, to render once.
export function useAgentAccountMove(confirm: (options: ConfirmOptions) => Promise<boolean>, fetchAgents: () => Promise<void>) {
  const { baseUrl } = useServer()
  const { addToast } = useToast()
  const { accountsFor, ask, dialog: accountDialog } = useAccountMove()

  const moveTo = useCallback(async (agent: AgentInfo) => {
    const question = reloadQuestion(agent, "Resume on another account")
    if (question && !await confirm(question)) return
    ask({
      verb: "Resume",
      current: agent.account ?? "",
      move: async (account) => { await restartOnAccount(baseUrl, agent.task_id, account) },
      onMoved: (label) => {
        addToast(`Resumed ${agent.task_id} on ${label}`, "success")
        void fetchAgents()
      },
    })
  }, [ask, addToast, baseUrl, confirm, fetchAgents])

  const accountMoveOf = useCallback((agent: AgentInfo | undefined): SandboxSwitch | undefined => {
    if (!agent || !canMoveAgentAccount(agent) || accountsFor(agent.account ?? "").length === 0) return undefined
    return { label: "Resume on account…", onSelect: () => { void moveTo(agent) } }
  }, [accountsFor, moveTo])

  return { accountMoveOf, accountDialog }
}
