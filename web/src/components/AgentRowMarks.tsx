import type { ReactNode } from "react"
import { Bell, Bot, Crown, Diamond, Gauge, Network, ShieldOff, TriangleAlert } from "lucide-react"
import type { AgentInfo } from "../lib/agentWire"
import { glanceSection, reeveWaitLabel, unreadDone } from "../lib/agentStage"
import { needsYouWords } from "../lib/agentRows"
import { subagentsLabel } from "../lib/agentGlance"
import { useReeveName } from "../lib/reeveName"
import { formatAgentTime } from "../lib/agentList"
import { useNow } from "../hooks/useNow"
import { cn } from "../lib/utils"

// One mark: an icon that names itself, for those who cannot see its colour
// as well as for a pointer resting on it.
export function Mark({ label, className, children }: { label: string; className: string; children: ReactNode }) {
  return <span role="img" aria-label={label} title={label} className={cn("flex shrink-0 items-center", className)}>{children}</span>
}

// useReeveWait says how long an agent waiting on the Reeve has waited:
// "Waiting on the Reeve for 4m".
function useReeveWait(agent: AgentInfo, label: string): string {
  const now = useNow(30_000)
  if (!label) return ""
  const since = agent.waiting_since ? Date.parse(agent.waiting_since) : NaN
  const waited = Number.isNaN(since) ? "" : formatAgentTime(Math.max(0, Math.floor((now - since) / 1000)))
  return waited ? `${label} for ${waited}` : label
}

// AgentRowMarks are the exceptions of an agent's row, as icons after its
// key (LEG-873): an error or what needs the operator, a wait on the Reeve,
// a context window 70% full or more, sub-agents still running, the Eval tag
// of an eval's agent (LEG-923), the sandbox left open, notifications, and a
// note to read. Nothing when all is usual.
export function AgentRowMarks({ agent, contextShare, size = 12 }: { agent: AgentInfo; contextShare?: number; size?: number }) {
  const reeve = useReeveName()
  const needs = needsYouWords(agent)
  const reeveWait = useReeveWait(agent, reeveWaitLabel(agent, reeve).replace(/^◈ /, ""))
  const subagents = subagentsLabel(agent.background_jobs)
  const icon = { size, "aria-hidden": true } as const
  return (
    <>
      {agent.activity === "error" && glanceSection(agent) === "needs-you"
        ? <Mark label={needs} className="text-lw-error"><TriangleAlert {...icon} /></Mark>
        : needs && <Mark label={needs} className="text-lw-needs"><Diamond {...icon} /></Mark>}
      {reeveWait && <Mark label={reeveWait} className="text-[var(--theme-keyword,#a78bfa)]"><Crown {...icon} /></Mark>}
      {contextShare !== undefined && contextShare >= 70 && (
        <Mark label={`Context ${contextShare}% full`} className={contextShare >= 85 ? "text-lw-error" : "text-lw-needs"}><Gauge {...icon} /></Mark>
      )}
      {subagents && <Mark label={subagents} className="text-lw-live"><Bot {...icon} /></Mark>}
      {agent.eval && <span title="An eval's agent: a trial or a judge, not your work" className="shrink-0 rounded-sm bg-lw-raised px-1 text-[0.6875rem] font-medium leading-4 text-lw-text-2">Eval</span>}
      {agent.unsandboxed && <Mark label="Outside Legato's sandbox: it sees your whole home folder" className="text-lw-needs"><ShieldOff {...icon} /></Mark>}
      {agent.docker_host_network && <Mark label="Its containers may use the host's network" className="text-lw-needs"><Network {...icon} /></Mark>}
      {agent.notify_enabled && <Mark label="Notifications on" className="text-lw-link"><Bell {...icon} /></Mark>}
      {unreadDone(agent) && (
        <Mark label="Unread: finished with a note for you" className=""><span className="size-2 rounded-full bg-lw-done" /></Mark>
      )}
    </>
  )
}
