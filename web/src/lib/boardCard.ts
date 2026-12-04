import type { BoardCard } from "./board-types"
import { agentToolLabel } from "./agentKind"
import { providerLabel } from "./providers"
import { reeveUnanswered } from "./agentStage"
import { reeveName, type ReeveName } from "./reeveName"

export function formatDuration(seconds: number): string {
  if (seconds <= 0) return ""
  const minutes = Math.floor(seconds / 60)
  if (minutes < 1) return "<1m"
  const hours = Math.floor(minutes / 60)
  const remaining = minutes % 60
  if (hours === 0) return `${remaining}m`
  if (remaining === 0) return `${hours}h`
  return `${hours}h ${remaining}m`
}

export interface StripLook {
  glyph: string
  // What the agent does: Working, Waiting, Your turn, Error, Finished. Whether
  // the card needs the operator is its work's to say (cardWork.ts).
  label: string
  time: number
  tint: string
  tone: string
  // Whether the strip names the stage (its track and word) after the label:
  // not under Finished, which the label says.
  stage: boolean
  // Why the agent is at its stage, the first part of the strip to be cut.
  reason: string
  // The agent tool, for the strip's tooltip: the strip leaves it out.
  tool: string
}

// The Reeve's violet, for an agent waiting on it.
const reeveTint = "bg-[var(--theme-keyword,#8b5cf6)]/15"
const reeveTone = "text-[var(--theme-keyword,#a78bfa)]"

// secondsSince is how long ago an RFC 3339 time was, 0 for none.
function secondsSince(when: string | undefined): number {
  const at = when ? Date.parse(when) : NaN
  return Number.isNaN(at) ? 0 : Math.max(0, Math.floor((Date.now() - at) / 1000))
}

// What an agent in each state looks like on a card, leading with what it
// does, then its stage and why; the agent tool is in the tooltip.
export function agentStripLook(card: BoardCard, reeve: ReeveName = reeveName()): StripLook {
  const tool = card.agent_kind ? agentToolLabel(card.agent_kind, card.agent_engram) : ""
  const reason = card.stage_reason ?? ""
  const quiet = { stage: true, reason, tool }
  switch (card.agent_state) {
    case "working":
      // While its managed stop hooks check its work: "Working · checking codeeval".
      return { glyph: "●", label: card.agent_hook_gate ? `Working · ${card.agent_hook_gate}` : "Working", time: card.working_seconds, tint: "bg-lw-live-soft", tone: "text-lw-live", ...quiet }
    case "waiting":
      return { glyph: "◇", label: "Waiting", time: card.waiting_seconds, tint: "bg-lw-idle-soft", tone: "text-lw-text", stage: true, reason: "", tool }
    case "error":
      return { glyph: "✕", label: "Error", time: card.error_seconds, tint: "bg-lw-error-soft", tone: "text-lw-error", stage: true, reason: "", tool }
    case "background":
      // Waiting on work it started: working, in green, in its own words.
      return { glyph: "◌", label: "Working · background", time: 0, tint: "bg-lw-live-soft", tone: "text-lw-live", ...quiet }
    case "mixed": {
      // Of several agents, those that work.
      const working = card.needs_you?.working_agents ?? 0
      if (working > 0) return { glyph: "●", label: `${working} working`, time: card.working_seconds, tint: "bg-lw-live-soft", tone: "text-lw-live", ...quiet }
      return { glyph: "◐", label: "Agents disagree", time: 0, tint: "bg-lw-idle-soft", tone: "text-lw-text-2", ...quiet }
    }
  }
  const spent = card.working_seconds + card.waiting_seconds + card.error_seconds
  if (card.waiting_on === "reeve" && (card.glance === "working" || card.glance === "your_turn")) {
    // Its turn ended on a message to the Reeve, which may not have answered
    // for a while: the Reeve's to answer, never Needs you (LEG-787).
    const label = card.glance === "working" ? `Waiting on ${reeve.mid}` : reeveUnanswered(card.waiting_since, reeve)
    return { glyph: "◈", label, time: secondsSince(card.waiting_since), tint: reeveTint, tone: reeveTone, ...quiet }
  }
  if (card.glance === "finished") {
    const note = (card.needs_you?.items?.done ?? 0) > 0 ? "a note for you" : ""
    return { glyph: "✓", label: "Finished", time: spent, tint: "bg-lw-done-soft", tone: "text-lw-done", stage: false, reason: [reason, note].filter(Boolean).join(" · "), tool }
  }
  return { glyph: "◇", label: card.glance === "your_turn" ? "Your turn" : "Idle", time: spent, tint: "bg-lw-idle-soft", tone: "text-lw-text", ...quiet }
}

// What a named slot's chip says of its agent: what it is doing, not its
// stage, since a reviewer slot is Reviewing until its pass is posted:
// "reviewer ● working", "reviewer ◇ waiting", "reviewer ✓ done".
export function slotChipLabel(slot: string, state: string, stage?: string): string {
  if (stage === "finished") return `${slot} ✓ done`
  switch (state) {
    case "working":
    case "background":
      return `${slot} ● working`
    case "waiting":
      return `${slot} ◇ waiting`
    case "error":
      return `${slot} ✕ error`
    default:
      return `${slot} ○ idle`
  }
}

// The color a task's priority is written in: red for high, amber for medium.
export function priorityTone(priority: string): string {
  switch (priority.toLowerCase()) {
    case "highest":
    case "high":
      return "text-lw-error"
    case "medium":
      return "text-lw-needs"
    default:
      return ""
  }
}

// Where a card's task comes from, as its header says it: the source by name
// and the ticket's key ("Burnlite · LEG-386", "local · f41p6uf0"); a
// worker's copy adds the main it came from ("← erebus"), an away task the
// worker it is on ("→ vm-1").
export function cardSource(card: Pick<BoardCard, "id" | "provider" | "remote_id" | "handoff_from" | "away">): string {
  const key = card.remote_id || card.id
  let text = card.provider ? `${providerLabel(card.provider)} · ${key}` : `local · ${card.id}`
  if (card.handoff_from) text += ` ← ${card.handoff_from.main}`
  if (card.away) text += ` → ${card.away.worker}`
  return text
}

// A task imported from a Burnlite Milestone.
export function isMilestone(card: Pick<BoardCard, "issue_type">): boolean {
  return card.issue_type === "Milestone"
}
