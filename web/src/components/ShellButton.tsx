import { useState } from "react"
import { SquareTerminal, X } from "lucide-react"
import { useServer } from "../hooks/useServer"
import { useAgentSlots } from "../hooks/useAgentSlots"
import type { AgentInfo } from "../lib/agentWire"
import { closeShell, isOperatorShell, openShell, shellUnavailable } from "../lib/operatorShell"
import { cn } from "../lib/utils"

const look = "flex h-[30px] shrink-0 items-center gap-1.5 rounded-md border border-lw-line-strong bg-lw-raised px-3 text-xs text-lw-text transition-colors enabled:hover:border-[var(--theme-border,#4a4955)] disabled:cursor-not-allowed disabled:opacity-50"

// ShellButton opens your own shell in the folder the agent in view works in,
// in its card's shell slot (LEG-1112), or, on that shell, closes it. It
// needs the page's agents to know the agent's folder and to put the shell
// in view: nothing is drawn outside an AgentSlotsProvider.
export function ShellButton({ agentId, className }: { agentId: string; className?: string }) {
  const slots = useAgentSlots()
  const agent = slots?.agents.find((candidate) => candidate.task_id === agentId)
  if (!slots || !agent) return null
  const Shown = isOperatorShell(agent) ? CloseShell : OpenShell
  return <Shown agent={agent} onSelect={slots.onSelect} className={className} />
}

interface ShellActionProps {
  agent: AgentInfo
  onSelect: (agentId: string) => void
  className?: string
}

// useShellAction runs one press: the agent it returns is put in view, a
// failure is said as "Could not <what>: <why>.".
function useShellAction(what: string, onSelect: (agentId: string) => void) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")
  const run = async (action: () => Promise<string>) => {
    setBusy(true)
    setError("")
    try {
      onSelect(await action())
    } catch (err) {
      setError(`Could not ${what}: ${err instanceof Error ? err.message : String(err)}.`)
    } finally {
      setBusy(false)
    }
  }
  return { busy, error, run }
}

function OpenShell({ agent, onSelect, className }: ShellActionProps) {
  const baseUrl = useServer()?.baseUrl ?? ""
  const { busy, error, run } = useShellAction("open the shell", onSelect)
  const why = shellUnavailable(agent)
  return (
    <span className={cn("flex items-center gap-2", className)}>
      <button
        type="button"
        aria-label="Open shell"
        disabled={busy || why !== ""}
        onClick={() => run(async () => (await openShell(baseUrl, agent.task_id)).agent_id)}
        title={why || `Your own shell in ${agent.working_dir}`}
        className={look}
      >
        <SquareTerminal size={12} aria-hidden="true" />
        <span className="hidden sm:inline">Shell</span>
      </button>
      {error && <span role="alert" className="text-xs text-lw-error">{error}</span>}
    </span>
  )
}

function CloseShell({ agent, onSelect, className }: ShellActionProps) {
  const baseUrl = useServer()?.baseUrl ?? ""
  const { busy, error, run } = useShellAction("close the shell", onSelect)
  const card = agent.card_task_id || agent.task_id.replace(/_shell$/, "")
  return (
    <span className={cn("flex items-center gap-2", className)}>
      <button type="button" disabled={busy} onClick={() => run(async () => { await closeShell(baseUrl, agent.task_id); return card })} title="End this shell; the card's agents keep running" className={look}>
        <X size={12} aria-hidden="true" />
        Close shell
      </button>
      {error && <span role="alert" className="text-xs text-lw-error">{error}</span>}
    </span>
  )
}
