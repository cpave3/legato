// Where a pull request stands (LEG-725): the server's one verdict on what it
// last read of GitHub (service.PRStatusView), which every surface shows as it
// is. Nothing here decides whether CI fails or a pull request can merge. See
// docs/ai/pr-tracking.md § Where a pull request stands.

export type PullState = "merged" | "closed" | "unread" | "draft" | "conflicts" | "failing" | "changes" | "cancelled" | "running" | "review" | "behind" | "blocked" | "unknown" | "rechecking" | "ready"

export type PullTone = "done" | "live" | "error" | "needs" | "muted"

export interface PullStatus {
  state: PullState
  // The headline: "CI failing: web", "Ready to merge".
  label: string
  tone: PullTone
  // Everything its merge waits for, the headline first; none when ready.
  reasons?: { kind: PullState; text: string }[]
  // Worth knowing, and holding nothing up: "Also failing on main: docs".
  notes?: string[]
  checks?: "passing" | "failing" | "pending" | "cancelled" | "not_run"
  failing?: string[]
  pending?: string[]
  on_base?: string[]
  // Checks GitHub held without running them (action_required, stale).
  not_run?: string[]
  review_decision?: string
  approved_at_head?: boolean
  merge_state?: string
  head?: string
  // When GitHub was read; absent before it was.
  read_at?: string
}

const toneClasses: Record<PullTone, string> = {
  done: "text-lw-done",
  live: "text-lw-live",
  error: "text-lw-error",
  needs: "text-lw-needs",
  muted: "text-lw-text-2",
}

export function pullToneClass(tone: PullTone): string {
  return toneClasses[tone]
}

// pullStatus is a tracked pull request's status; one the server says nothing
// of is not read.
export function pullStatus(pr: { status?: PullStatus; state: string }): PullStatus {
  if (pr.status) return pr.status
  switch (pr.state.toUpperCase()) {
    case "MERGED": return { state: "merged", label: "Merged", tone: "done" }
    case "CLOSED": return { state: "closed", label: "Closed, not merged", tone: "muted" }
  }
  return { state: "unread", label: "Not read yet", tone: "muted" }
}

// layerStatus is a review loop's layer's status; a server from before it
// sent one says only its state.
export function layerStatus(layer: { status?: PullStatus; state?: string }): PullStatus {
  return pullStatus({ status: layer.status, state: layer.state ?? "" })
}

// pullText is the whole verdict in a line.
export function pullText(status: PullStatus): string {
  return status.reasons && status.reasons.length > 0 ? status.reasons.map(reason => reason.text).join(" · ") : status.label
}

// The kinds of reason that stand until someone acts.
const blockerKinds = new Set<PullState>(["conflicts", "failing", "changes", "cancelled", "review", "behind", "blocked"])

export function pullBlockers(status: PullStatus): string[] {
  return (status.reasons ?? []).filter(reason => blockerKinds.has(reason.kind)).map(reason => reason.text)
}

// asOf says when GitHub was read: "as of just now", "as of 2 min ago"; ""
// before it was.
export function asOf(readAt: string | undefined, now: number): string {
  if (!readAt) return ""
  const seconds = Math.max(0, Math.floor((now - Date.parse(readAt)) / 1000))
  if (!Number.isFinite(seconds)) return ""
  if (seconds < 60) return "as of just now"
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return `as of ${minutes} min ago`
  const hours = Math.floor(minutes / 60)
  return hours < 24 ? `as of ${hours} h ago` : `as of ${Math.floor(hours / 24)} d ago`
}

// oldestRead is the oldest of some statuses' reads; undefined while one was
// not read.
export function oldestRead(statuses: PullStatus[]): string | undefined {
  if (statuses.length === 0 || statuses.some(status => !status.read_at)) return undefined
  return statuses.map(status => status.read_at!).reduce((a, b) => (a < b ? a : b))
}
