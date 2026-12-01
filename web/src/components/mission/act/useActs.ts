import { createContext, useContext } from "react"
import type { WorkChoice, WorkDecision, WorkItem, WorkWaiting } from "../../../lib/workItems"

// What Mission Control's buttons act through, on the page and on an item's
// own (ActsProvider).

export interface Acts {
  // Legato works out no states: nothing acts.
  off: boolean
  // press reads what a decision rests on, and says whether it holds.
  press: (item: WorkItem, decision: WorkDecision, how?: { choice?: string; check?: boolean }) => Promise<{ held: boolean; waiting?: WorkWaiting }>
  // take presses a choice, and makes it by the call; false when it was not.
  take: (item: WorkItem, decision: WorkDecision, choice: string, call: () => Promise<unknown>) => Promise<boolean>
  // choose takes a choice, asking first where it must.
  choose: (item: WorkItem, decision: WorkDecision, choice: WorkChoice) => void
  // decide opens where a decision is taken in place, once it was read.
  decide: (item: WorkItem, decision: WorkDecision) => void
  park: (item: WorkItem) => void
  // refuse says the browser did not open a decision's tab.
  refuse: (item: WorkItem, decision: WorkDecision) => void
  // said is how a decision's last press went: busy, why it failed, that the
  // tab was refused, or why it no longer holds, until it is read again.
  said: (item: WorkItem, decision: WorkDecision) => { busy?: boolean; error?: string; refused?: boolean; moved?: string }
}

export const ActsContext = createContext<Acts | null>(null)

export function useActs(): Acts {
  const acts = useContext(ActsContext)
  if (!acts) throw new Error("Mission Control's actions need an ActsProvider")
  return acts
}
