import { useCallback, useEffect, useMemo, useState } from "react"
import { useAgentPlugins } from "../../hooks/useAgentPlugins"
import { useAgentChanges } from "../../hooks/useAgentChanges"
import { useAgentUIItems } from "../../hooks/useAgentUI"
import { useArtifactPanel } from "../../hooks/useArtifactPanel"
import { useMainWidth } from "../../hooks/useMainWidth"
import { useRelatedAgents } from "../../hooks/useRelatedAgents"
import { useReviewBriefing, useUnseenBriefingPages } from "../../hooks/useReviewBriefing"
import { useTaskActivity } from "../../hooks/useTaskActivity"
import { useTaskCard } from "../../hooks/useTaskCard"
import { knownTotals } from "../../lib/agentChanges"
import type { AgentInfo } from "../../lib/agentWire"
import { mergeRelated } from "../../lib/relatedWork"
import { relatedTally } from "../../lib/relatedRuns"
import type { SidePanel, SidePanelsProps } from "../AgentChatHeader"

// The work related to an agent's task: what its card and its own task have,
// the agents on the other side of its reviews, and the card itself.
export function useRelatedWork(selectedId: string | null, agent: AgentInfo | undefined) {
  // The card the agent's work is for. A workflow's agent runs on the run's
  // own task, where what it makes (its plans, its reviews) is kept, so its
  // related work is that task's and the card's together. A named slot's
  // agent ID is no task: its slot's card is.
  const cardId = agent ? agent.attribution_task_id || agent.task_id : ""
  const backingId = agent ? agent.card_task_id || agent.task_id : ""
  const { items: cardWork } = useTaskActivity(cardId)
  const { items: ownWork } = useTaskActivity(backingId === cardId ? "" : backingId)
  const work = useMemo(() => mergeRelated(ownWork, cardWork), [ownWork, cardWork])
  const agents = useRelatedAgents(selectedId ?? "")
  const read = useTaskCard(cardId)
  const card = read?.id === cardId ? read : null
  const pullRequest = card?.pr_meta?.pr_number || undefined
  return { cardId, card, work, agents, pullRequest }
}

export type RelatedWork = ReturnType<typeof useRelatedWork>

// What the agent has made, counted for its header: a native session draws its
// cards in the conversation, a terminal session has only the panel to show
// them in. A studio is a tool the person works in, not something the agent
// made to be read: it is not counted, and has its own way in. The review
// briefing on the agent's branch is listed with the artifacts, and marked new
// when a page appears or is rebuilt.
function useArtifactCounts(selectedId: string | null, native: boolean, panelOpen: boolean) {
  const { items } = useAgentUIItems(selectedId)
  const briefing = useReviewBriefing(selectedId)
  const freshPages = useUnseenBriefingPages(selectedId, briefing.pages, panelOpen)
  const counted = items.filter((item) => item.format !== "studio" && (!native || item.placement === "panel"))
  return {
    count: counted.length + briefing.pages.length,
    freshPages,
    studio: items.findLast((item) => item.format === "studio"),
  }
}

// The panel open in place of the artifacts, which keep their own state.
function useOtherPanel({ open: artifactsOpen, close: closeArtifacts, toggle: toggleArtifacts }: ReturnType<typeof useArtifactPanel>) {
  const [other, setOther] = useState<"related" | "changes" | null>(null)
  useEffect(() => {
    if (artifactsOpen) setOther(null)
  }, [artifactsOpen])
  const closeOther = useCallback(() => setOther(null), [])
  const onSelect = useCallback((panel: SidePanel) => {
    if (panel === "artifacts") {
      setOther(null)
      toggleArtifacts()
      return
    }
    if (other !== panel) closeArtifacts()
    setOther(other === panel ? null : panel)
  }, [closeArtifacts, other, toggleArtifacts])
  return { other, closeOther, onSelect }
}

// The column beside the chat: the work related to the agent's task, what the
// agent has shown, or what its work has changed. The header switches between them.
export function useSidePanels({ selectedId, agent, swarmInView, related, link }: {
  selectedId: string | null
  agent: AgentInfo | undefined
  // The swarm's events have a column of their own.
  swarmInView: boolean
  related: RelatedWork
  // An artifact the page's address names, and how to say it was taken.
  link: { artifact: { agentId: string; itemId: string } | null; taken: () => void }
}) {
  // The artifact panel needs room beside the conversation (and beside the
  // swarm event log, when there is one), in the width left beside the
  // navigation and the Attention rail. Without it, it is a full-screen sheet,
  // as on a phone.
  const sheet = useMainWidth() < (swarmInView ? 1436 : 1036)
  const artifacts = useArtifactPanel(selectedId, !sheet)
  const { open: artifactsOpen, openItem, showFor } = artifacts
  const { artifact, taken } = link
  useEffect(() => {
    if (!artifact) return
    showFor(artifact.agentId, artifact.itemId)
    taken()
  }, [artifact, taken, showFor])

  const { count, freshPages, studio } = useArtifactCounts(selectedId, Boolean(agent?.has_chimera_endpoint), artifactsOpen)
  const { other, closeOther, onSelect } = useOtherPanel(artifacts)
  const plugins = useAgentPlugins(selectedId, agent)
  const { changes } = useAgentChanges(selectedId, "base", agent?.activity)

  const unseen = selectedId ? artifacts.unseen[selectedId] ?? 0 : 0
  const tally = relatedTally(related.work)
  const panels: SidePanelsProps = {
    open: artifactsOpen ? "artifacts" : other,
    // The card itself is always linked, and its pull request when it has one.
    related: {
      count: tally.count + related.agents.length + 1 + (related.pullRequest ? 1 : 0),
      live: tally.live,
    },
    artifacts: { count, fresh: unseen + freshPages },
    changes: knownTotals(changes),
    onSelect,
    plugins: plugins.buttons,
    studio: studio ? { onOpen: () => openItem(studio.id, 0) } : undefined,
  }
  return { panels, artifacts, sheet, closeOther, plugins }
}

export type SidePanels = ReturnType<typeof useSidePanels>
