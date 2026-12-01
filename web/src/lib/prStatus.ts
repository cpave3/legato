import type { PRMetaView } from "./board-types"
import { pullStatus, pullToneClass, type PullState, type PullTone } from "./pullStatus"

// What a board card shows of one pull request: the server's verdict
// (pullStatus), and what else is worth saying. Whether the operator should act
// is the card's work's to say. See docs/ai/web-ui.md § Per-card indicators.

// "held" is a pull request ready itself, above a layer that is not.
export type PRState = PullState | "held"

export interface PRStatus {
  state: PRState
  word: string
  tone: PullTone
  detail: string[]
  readAt?: string
}

export const prToneClass = pullToneClass

function comments(count: number): string[] {
  if (count <= 0) return []
  return [count === 1 ? "1 comment" : `${count} comments`]
}

// prStatus says how a pull request stands on a card. heldBelow says a layer
// below it in its stack is not ready, so one that is cannot merge yet.
export function prStatus(pr: PRMetaView, heldBelow = false): PRStatus {
  const status = pullStatus(pr)
  const more = (status.reasons ?? []).slice(1).map(reason => reason.text)
  const out: PRStatus = { state: status.state, word: status.label, tone: status.tone, detail: [...more, ...(status.notes ?? []), ...comments(pr.comment_count)], readAt: status.read_at }
  if (status.state === "merged" || status.state === "closed") return { ...out, detail: [] }
  if (status.state === "ready" && heldBelow) return { ...out, state: "held", word: "Waits on a layer below", tone: "muted" }
  return out
}
