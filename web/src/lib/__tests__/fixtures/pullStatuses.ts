import type { PullState, PullStatus, PullTone } from "../../pullStatus"

const tones: Partial<Record<PullState, PullTone>> = { merged: "done", ready: "live", rechecking: "live", conflicts: "error", failing: "error", changes: "error", cancelled: "needs", running: "needs", review: "needs", behind: "needs", blocked: "needs" }
const texts: Record<PullState, string> = {
  merged: "Merged", closed: "Closed, not merged", unread: "Not read yet", draft: "Draft", conflicts: "Conflicts", failing: "CI failing: go", changes: "Changes requested",
  cancelled: "Check cancelled: go", running: "Checks running (E2E)", review: "Blocked: needs a required review", behind: "Behind its base", blocked: "Blocked by branch protection",
  unknown: "GitHub is working out if it merges", rechecking: "Was ready: GitHub is checking again whether it merges", ready: "Ready to merge",
}

// pull is a status as the server sends it, for these reasons, worst first;
// merged, closed, unread and ready have none.
export function pull(kinds: PullState | PullState[], over: Partial<PullStatus> = {}): PullStatus {
  const list = Array.isArray(kinds) ? kinds : [kinds]
  const state = list[0]
  const alone = ["merged", "closed", "unread", "ready"].includes(state)
  return {
    state, label: texts[state], tone: tones[state] ?? "muted",
    ...(alone ? {} : { reasons: list.map(kind => ({ kind, text: texts[kind] })) }),
    checks: list.includes("failing") ? "failing" : list.includes("running") ? "pending" : "passing",
    ...(state === "unread" ? {} : { read_at: "2026-11-30T02:00:00Z" }), ...over,
  }
}
