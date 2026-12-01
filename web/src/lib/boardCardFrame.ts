import { awayStrip, type AwayStrip } from "./away"
import type { BoardCard } from "./board-types"
import { isMilestone, priorityTone } from "./boardCard"
import { shownWork, workLook, type CardEdge } from "./cardWork"

// What frames a board card, apart from how it is drawn: the strips at its
// foot and its steady edge. See components/board/BoardCard.tsx.

export interface CardFrame {
  // An away task's handoff: where it is.
  away: AwayStrip | null
  // Whether the agent's own strip shows: it does while an agent runs here.
  agentStrip: boolean
  // An agent a crash interrupted, to resume.
  interrupted: { agentKind: string } | null
  // The edge is the work's, as the engine has it: no work, no edge.
  edge: CardEdge
}

export function cardFrame(card: BoardCard): CardFrame {
  const work = shownWork(card.work)
  const edge = work ? workLook(work).edge : ""
  if (card.away) return { away: awayStrip(card.away), agentStrip: false, interrupted: null, edge }
  const stopped = card.needs_you?.interrupted
  const interrupted = stopped?.resumable && !card.agent_active ? { agentKind: stopped.agent_kind ?? "" } : null
  return { away: null, agentStrip: card.agent_active, interrupted, edge }
}

export interface MetaPart {
  key: string
  text: string
  className?: string
}

// cardMetaParts is the line under a card's title: what the task is, then
// how it is going.
export function cardMetaParts(card: BoardCard, showWorkspace: boolean): MetaPart[] {
  return [...taskParts(card, showWorkspace), ...progressParts(card)]
}

function taskParts(card: BoardCard, showWorkspace: boolean): MetaPart[] {
  const parts: MetaPart[] = []
  if (card.priority) parts.push({ key: "priority", text: card.priority, className: priorityTone(card.priority) })
  // A Milestone is a tag in the header.
  if (card.issue_type && !isMilestone(card)) parts.push({ key: "type", text: card.issue_type })
  // On a worker, a workspace named after the main says what the header does.
  if (showWorkspace && card.workspace_name && card.workspace_name !== card.handoff_from?.main) parts.push({ key: "workspace", text: card.workspace_name })
  return parts
}

function progressParts(card: BoardCard): MetaPart[] {
  const parts: MetaPart[] = []
  const swarm = card.swarm_stats
  if (swarm && swarm.total > 0) parts.push({ key: "swarm", text: `${swarm.done}/${swarm.total} workers`, className: "text-lw-link" })
  if (card.blocked_by && card.blocked_by.length > 0) parts.push({ key: "blocked", text: `Blocked by ${card.blocked_by.join(", ")}`, className: "text-lw-error" })
  if (card.milestone) parts.push({ key: "milestone", text: card.milestone, className: "font-lw-mono" })
  for (const label of card.labels ?? []) parts.push({ key: `label-${label}`, text: label })
  return parts
}
