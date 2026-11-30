import type { PRMetaView } from "./board-types"
import { prIsMine } from "./macros"
import { pullStatus, pullToneClass, type PullState, type PullTone } from "./pullStatus"

// What a board card shows of one pull request: the server's verdict
// (pullStatus), what else is worth saying, and whether the operator should
// act on it. See docs/ai/web-ui.md § Per-card indicators.

// "held" is a pull request ready itself, above a layer that is not.
export type PRState = PullState | "held"

export interface PRStatus {
  state: PRState
  word: string
  tone: PullTone
  detail: string[]
  readAt?: string
  // Whether the operator should act on it, and which macro does: Address
  // feedback on their own (my_pr), Review on someone else's (others_pr).
  needsYou: boolean
  action?: "my_pr" | "others_pr"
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
  const out: PRStatus = { state: status.state, word: status.label, tone: status.tone, detail: [...more, ...(status.notes ?? []), ...comments(pr.comment_count)], readAt: status.read_at, needsYou: false }
  if (status.state === "merged" || status.state === "closed") return { ...out, detail: [] }
  if (status.state === "draft") return out
  if (status.state === "ready" && heldBelow) return { ...out, state: "held", word: "Waits on a layer below", tone: "muted" }
  const kinds = new Set((status.reasons ?? []).map(reason => reason.kind))
  if (!prIsMine(pr)) {
    // Someone else's: the operator's part is the review, until one is given.
    const reviewed = status.review_decision === "APPROVED" || status.review_decision === "CHANGES_REQUESTED"
    if (!reviewed && status.state !== "unread") return { ...out, detail: ["Your review", ...out.detail], needsYou: true, action: "others_pr" }
    return out
  }
  if (kinds.has("failing") || kinds.has("changes")) return { ...out, needsYou: true, action: "my_pr" }
  return out
}
