import type { AgentInfo } from "../../lib/agentWire"
import { AgentChangesPanel } from "../AgentChangesPanel"
import { RelatedWorkPanel } from "../RelatedWorkPanel"
import type { RelatedWork, SidePanels } from "./useSidePanels"

// The panel open beside the selected agent's chat, apart from the artifacts.
export function OtherSidePanel({ agentId, agent, related, side, onOpenAgent }: {
  agentId: string | null
  agent: AgentInfo | undefined
  related: RelatedWork
  side: SidePanels
  onOpenAgent: (agentId: string) => void
}) {
  if (!agentId) return null
  if (side.panels.open === "changes") {
    return <AgentChangesPanel key={agentId} agentId={agentId} activity={agent?.activity} onClose={side.closeOther} mobile={side.sheet} />
  }
  if (side.panels.open !== "related" || !related.cardId) return null
  return (
    <RelatedWorkPanel
      items={related.work}
      agents={related.agents}
      onOpenAgent={onOpenAgent}
      card={related.card}
      cardId={related.cardId}
      onClose={side.closeOther}
      mobile={side.sheet}
    />
  )
}
