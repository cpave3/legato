import { createContext, useContext } from "react"
import type { AgentInfo } from "../lib/agentWire"

// The agents a page lists and how it puts one in view, for the tabs that
// switch between the agents of one task wherever an agent's header is drawn,
// and the shell button (AgentSlotsProvider in components/SlotTabs.tsx).
export interface AgentSlotsValue {
  agents: AgentInfo[]
  onSelect: (taskId: string) => void
}

export const AgentSlotsContext = createContext<AgentSlotsValue | null>(null)

// The agents of the page and how it puts one in view; null outside an
// AgentSlotsProvider.
export function useAgentSlots(): AgentSlotsValue | null {
  return useContext(AgentSlotsContext)
}
