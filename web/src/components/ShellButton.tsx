import { useState } from "react"
import { SquareTerminal, X } from "lucide-react"
import { useServer } from "../hooks/useServer"
import { closeShell, isOperatorShell, openShell, shellUnavailable } from "../lib/operatorShell"
import { cn } from "../lib/utils"
import { useAgentSlots } from "../hooks/useAgentSlots"

const look = "flex h-[30px] shrink-0 items-center gap-1.5 rounded-md border border-lw-line-strong bg-lw-raised px-3 text-xs text-lw-text transition-colors enabled:hover:border-[var(--theme-border,#4a4955)] disabled:cursor-not-allowed disabled:opacity-50"

// ShellButton opens your own shell in the folder the agent in view works in,
// in its card's shell slot (LEG-1112), or, on that shell, closes it. It
// needs the page's agents to know the agent's folder and to put the shell
// in view: nothing is drawn outside an AgentSlotsProvider.
export function ShellButton({ agentId, className }: { agentId: string; className?: string }) {
  const slots = useAgentSlots()
  const baseUrl = useServer()?.baseUrl ?? ""
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")
  const agent = slots?.agents.find((candidate) => candidate.task_id === agentId)
  if (!slots || !agent) return null

  const run = async (what: string, action: () => Promise<string>) => {
    setBusy(true)
    setError("")
    try {
      slots.onSelect(await action())
    } catch (err) {
      setError(`Could not ${what}: ${err instanceof Error ? err.message : String(err)}.`)
    } finally {
      setBusy(false)
    }
  }

  if (isOperatorShell(agent)) {
    const card = agent.card_task_id || agentId.replace(/_shell$/, "")
    return (
      <span className={cn("flex items-center gap-2", className)}>
        <button type="button" disabled={busy} onClick={() => run("close the shell", async () => { await closeShell(baseUrl, agentId); return card })} title="End this shell; the card's agents keep running" className={look}>
          <X size={12} aria-hidden="true" />
          Close shell
        </button>
        {error && <span role="alert" className="text-xs text-lw-error">{error}</span>}
      </span>
    )
  }

  const why = shellUnavailable(agent)
  return (
    <span className={cn("flex items-center gap-2", className)}>
      <button
        type="button"
        aria-label="Open shell"
        disabled={busy || why !== ""}
        onClick={() => run("open the shell", async () => (await openShell(baseUrl, agentId)).agent_id)}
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
