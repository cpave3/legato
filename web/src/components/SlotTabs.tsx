import { createContext, useContext, useMemo, type ReactNode } from "react"
import type { AgentInfo } from "../lib/agentWire"
import { agentToolLabel } from "../lib/agentKind"
import { taskGroupOf } from "../lib/agentTasks"
import { cn } from "../lib/utils"
import { AgentDot } from "./AgentDot"

// The agents a page lists and how it puts one in view, for the tabs that
// switch between the agents of one task wherever an agent's header is drawn.
interface AgentSlotsValue {
  agents: AgentInfo[]
  onSelect: (taskId: string) => void
}

const AgentSlotsContext = createContext<AgentSlotsValue | null>(null)

export function AgentSlotsProvider({ agents, onSelect, children }: AgentSlotsValue & { children: ReactNode }) {
  const value = useMemo(() => ({ agents, onSelect }), [agents, onSelect])
  return <AgentSlotsContext.Provider value={value}>{children}</AgentSlotsContext.Provider>
}

// SlotTabs names the agents of the task the agent in view works on, one tab
// each, and puts the chosen one in view. Nothing for a task with one agent,
// for the Reeve, or outside an AgentSlotsProvider.
export function SlotTabs({ taskId, phone = false, className }: { taskId: string; phone?: boolean; className?: string }) {
  const slots = useContext(AgentSlotsContext)
  const group = slots ? taskGroupOf(slots.agents, taskId) : undefined
  if (!slots || !group) return null
  return (
    <div
      role="tablist"
      aria-label={`Agents on ${group.displayKey}`}
      className={cn(
        "flex min-w-0 items-center gap-1",
        phone && "h-11 shrink-0 overflow-x-auto border-b border-[var(--theme-border,#222228)] bg-lw-ground px-2",
        className,
      )}
    >
      {group.slots.map(({ agent, label }) => {
        const selected = agent.task_id === taskId
        return (
          <button
            key={agent.task_id}
            type="button"
            role="tab"
            aria-selected={selected}
            title={agent.task_id}
            onClick={() => { if (!selected) slots.onSelect(agent.task_id) }}
            className={cn(
              "flex shrink-0 items-center gap-1.5 border px-2.5 font-lw text-xs transition-colors",
              phone ? "h-9 rounded-full" : "h-8 rounded-md",
              // A border, not a shadow: the named themes give a selected button a shadow of their own.
              selected ? "border-lw-accent-ring bg-lw-selected text-lw-text" : cn("text-lw-text-2 hover:bg-lw-raised hover:text-lw-text", phone ? "border-lw-line" : "border-transparent"),
            )}
          >
            <AgentDot agent={agent} />
            <span className="font-medium">{label}</span>
            {!phone && <span className="text-[11px] text-lw-text-2">{agentToolLabel(agent.agent_kind, agent.engram)}</span>}
          </button>
        )
      })}
    </div>
  )
}
