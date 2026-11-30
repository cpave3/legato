import { apiFetch } from "./api"
import type { ReviewAuthorAway, ReviewLoopAction, ReviewLoopFix, ReviewRunLayer, ReviewStewardView } from "./workflow"
import { layerStatus, pullBlockers, pullText } from "./pullStatus"
import { ago } from "./workflowView"

// The Shipping page's list (GET /api/shipping, LEG-706): every review loop
// Legato looks after, whichever caller opened it. internal/service
// review_shipping.go says what each field holds.

export type ShippingPhase = "authoring" | "reviewing" | "changes_requested" | "author_away" | "approved" | "watching" | "held" | "stuck" | "waiting_for_merge" | "ended"

export type ShippingLayer = ReviewRunLayer & { failing_checks?: string[] }

export type ShippingLoop = {
  loop_id: string
  kind: "run" | "child_run" | "handoff"
  caller: string
  caller_title?: string
  run_id?: string
  step?: string
  link: string
  task?: { id: string; title?: string }
  repo: string
  layers: ShippingLayer[]
  phase: ShippingPhase
  summary: string
  reason?: string
  pass: number
  max_passes: number
  checks?: "passing" | "failing" | "pending"
  // GitHub would let every open layer merge now, at the approved head.
  ready: boolean
  // When the open layers were all last read from GitHub.
  read_at?: string
  findings?: { total: number; blocking: number; nits: number; open: number }
  steward?: ReviewStewardView
  approval_stands?: string
  author_away?: ReviewAuthorAway
  fixes?: ReviewLoopFix[]
  author?: { task: string; title?: string; state: string }
  reviewer?: string
  reviewer_model?: string
  actions?: ReviewLoopAction[]
  needs_you: boolean
  open: boolean
  outcome?: string
  // GitHub's last read found every layer merged or closed before the loop
  // caught up: listed as ended with that outcome.
  settling?: boolean
  // An open layer's head is not the one the clean pass approved.
  head_moved?: boolean
  updated_at?: string
  closed_at?: string
}

export const fetchShipping = (baseUrl: string) => apiFetch(baseUrl, "/api/shipping").then(async response => {
  if (!response.ok) throw new Error(await response.text())
  return response.json() as Promise<{ loops: ShippingLoop[] }>
})

// A refresh's answer (POST /api/shipping/refresh, LEG-714): the list after
// GitHub was read again, when it was read, and what refused the read.
export type ShippingRefreshError = { repo?: string; code: "rate_limited" | "unreachable" | "refused" | "unavailable" | string; message: string; retry_at?: string }
export type ShippingRefresh = { loops: ShippingLoop[]; refreshed_at: string; errors?: ShippingRefreshError[] }

export const refreshShipping = (baseUrl: string) => apiFetch(baseUrl, "/api/shipping/refresh", { method: "POST" }).then(async response => {
  if (!response.ok) throw new Error((await response.text()) || `Refresh failed (${response.status})`)
  return response.json() as Promise<ShippingRefresh>
})

// A loop's status on the page, in the order the page lists them:
//   ready     the server says GitHub would let it merge now, at the approved
//             head: waiting only for the operator to merge it;
//   needs     needs the operator, but not to merge: held, stuck, failing or
//             blocked after approval, an author waiting on them;
//   agent     the author agent is at work: fixing findings, rebasing,
//             answering the steward;
//   review    a review pass runs or is due;
//   approved  approved, but not ready yet: what it waits for is its layers'
//             verdicts (the steward or the author sees to it);
//   ended     closed, or merged or closed on GitHub.
export type ShippingStatus = "ready" | "needs" | "agent" | "review" | "approved" | "ended"

export const shippingStatusOrder: ShippingStatus[] = ["ready", "needs", "agent", "review", "approved", "ended"]

// The phases whose next move is the author agent's.
const agentPhases = new Set<ShippingPhase>(["changes_requested", "author_away", "authoring"])

const approvedPhases = new Set<ShippingPhase>(["approved", "watching", "waiting_for_merge"])

function isActive(loop: ShippingLoop): boolean {
  return loop.open || loop.phase === "waiting_for_merge"
}

const openLayers = (loop: ShippingLoop) => loop.layers.filter(layer => !layer.state || layer.state === "open")

// layerText is what a layer's pull request waits for, named when the loop
// has several.
function layerText(loop: ShippingLoop, layer: ShippingLayer): string {
  return loop.layers.length > 1 ? `#${layer.number} ${pullText(layerStatus(layer))}` : pullText(layerStatus(layer))
}

// notReady is the first open layer that cannot merge yet, "" when none.
function notReady(loop: ShippingLoop): string {
  const layer = openLayers(loop).find(l => layerStatus(l).state !== "ready")
  return layer ? layerText(loop, layer) : ""
}

// blockedBy is what the operator should see to first: an open layer's
// blocker, "" when none stands.
function blockedBy(loop: ShippingLoop): string {
  for (const layer of openLayers(loop)) {
    const blocker = pullBlockers(layerStatus(layer))[0]
    if (blocker) return loop.layers.length > 1 ? `#${layer.number} ${blocker}` : blocker
  }
  return ""
}

export function shippingStatus(loop: ShippingLoop): ShippingStatus {
  if (!isActive(loop)) return "ended"
  if (loop.needs_you || loop.author?.state === "waiting") return "needs"
  const authorBusy = loop.author?.state === "working" || loop.author?.state === "background"
  if (agentPhases.has(loop.phase)) return "agent"
  // A pass under way is the reviewer's, whatever the author does meanwhile.
  if (loop.phase === "reviewing") return "review"
  if (authorBusy) return "agent"
  return loop.ready ? "ready" : "approved"
}

// statusLabel is the status in a few words, its detail after a dot.
export function statusLabel(loop: ShippingLoop): string {
  const status = shippingStatus(loop)
  switch (status) {
    case "ready": return "Ready to merge"
    case "needs":
      if (loop.phase === "held") return "Needs you · steward held"
      if (loop.phase === "stuck") return `Needs you · ${phaseWords(loop).replace(/^Stuck/, "stuck")}`
      if (loop.author?.state === "waiting") return "Needs you · author waiting for you"
      if (loop.head_moved) return "Needs you · new commits since approval"
      if (approvedPhases.has(loop.phase) && blockedBy(loop)) return `Needs you · ${blockedBy(loop)}`
      return "Needs you"
    case "agent": return loop.phase === "author_away" ? phaseWords(loop) : loop.findings?.open ? `Agent working · ${loop.findings.open} to fix` : "Agent working"
    case "review": return loop.max_passes > 0 ? `In review · pass ${Math.max(loop.pass, 1)} of ${loop.max_passes}` : `In review · pass ${Math.max(loop.pass, 1)}`
    case "approved": return `Approved · ${loop.head_moved ? "new commits since approval" : notReady(loop) || "not ready yet"}`
    case "ended": return outcomeWord(loop.outcome)
  }
}

// sortShipping lists loops by status, ready to merge first; within a
// status, as the server listed them.
export function sortShipping(loops: ShippingLoop[]): ShippingLoop[] {
  const rank = (loop: ShippingLoop) => shippingStatusOrder.indexOf(shippingStatus(loop))
  return loops.map((loop, i) => ({ loop, i })).sort((a, b) => rank(a.loop) - rank(b.loop) || a.i - b.i).map(({ loop }) => loop)
}

export type ShippingFilter = "ready" | "needs" | "active" | "ended"

// inFilter says whether a loop is shown under a filter: Ready to merge,
// Needs you (held, stuck, failing after approval, an author waiting on the
// operator), Active (open, or approved and waiting for the merge), Recently
// ended (a loop GitHub says merged or closed among them).
export function inFilter(loop: ShippingLoop, filter: ShippingFilter): boolean {
  switch (filter) {
    case "ready": return shippingStatus(loop) === "ready"
    case "needs": return shippingStatus(loop) === "needs"
    case "active": return isActive(loop)
    case "ended": return !isActive(loop)
  }
}

// updatedWords says when the list was last read: "Updated just now",
// "Updated 12 s ago"; "" before it was.
export function updatedWords(at: number, now: number): string {
  if (!at) return ""
  const seconds = Math.max(0, Math.round((now - at) / 1000))
  if (seconds < 5) return "Updated just now"
  if (seconds < 60) return `Updated ${seconds} s ago`
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return `Updated ${minutes} min ago`
  return `Updated ${Math.floor(minutes / 60)} h ago`
}

// refreshErrorWords says why GitHub was not read for a refresh.
export function refreshErrorWords(error: ShippingRefreshError, now: number = Date.now()): string {
  const repo = error.repo ? ` ${error.repo}` : ""
  switch (error.code) {
    case "rate_limited": {
      const until = error.retry_at ? Date.parse(error.retry_at) : NaN
      const minutes = Number.isNaN(until) ? 0 : Math.max(1, Math.ceil((until - now) / 60_000))
      return `GitHub rate-limited the read of${repo || " the pull requests"}${minutes ? `: try again in ${minutes} min` : ""}`
    }
    case "unreachable": return `Couldn't reach GitHub for${repo || " the pull requests"}: ${error.message}`
    case "refused": return `GitHub refused the read of${repo || " the pull requests"}: ${error.message}`
    default: return error.message
  }
}

// draftProblemWords says why a loop could not turn its pull requests into
// drafts (LEG-712); "" when nothing stood in the way.
export function draftProblemWords(loop: ShippingLoop): string {
  const problems = [...new Set(loop.layers.map(layer => layer.draft_problem).filter(Boolean))]
  return problems.length > 0 ? `Not a draft: ${problems.join("; ")}` : ""
}

// phaseWords says where a loop stands, in a few words.
export function phaseWords(loop: ShippingLoop): string {
  switch (loop.phase) {
    case "authoring": return "Author working"
    case "reviewing": return loop.max_passes > 0 ? `Reviewing · pass ${Math.max(loop.pass, 1)} of ${loop.max_passes}` : `Reviewing · pass ${Math.max(loop.pass, 1)}`
    case "changes_requested": return loop.findings?.open ? `Changes requested · ${loop.findings.open} blocking` : "Changes requested"
    case "author_away": return "Waiting for the author to come back"
    case "approved": return "Approved"
    case "watching": return "Steward watching"
    case "held": return "Steward held"
    case "stuck":
      if (loop.steward && loop.steward.max_reentries > 0 && loop.steward.reentries >= loop.steward.max_reentries) return "Stuck at the re-entry limit"
      return loop.summary || "Stuck"
    case "waiting_for_merge": return "Approved · waiting for the merge"
    case "ended": return loop.summary || "Ended"
  }
}

// ciWords is where a loop's open pull requests stand, as the board and
// GitHub say it: the verdict of each, named when the loop has several, with
// what is worth knowing besides.
export function ciWords(loop: ShippingLoop): string {
  return openLayers(loop).map(layer => [layerText(loop, layer), ...(layerStatus(layer).notes ?? [])].join(" · ")).join(" · ")
}

// ciTrouble says a layer has something that stands until someone acts.
export function ciTrouble(loop: ShippingLoop): boolean {
  return openLayers(loop).some(layer => pullBlockers(layerStatus(layer)).length > 0)
}

const wakeWords: Record<string, string> = {
  pushed: "a push", disputed: "a disputed finding", merged: "a merge", closed: "a close", idle: "idleness", ended: "End",
}

// stewardWords says what the steward last did and when: "Last woke: a push
// · 5m ago". Empty when no steward watches or it never woke.
export function stewardWords(loop: ShippingLoop, now: number): string {
  const steward = loop.steward
  if (!steward?.last_wake) return ""
  const wake = wakeWords[steward.last_wake] ?? steward.last_wake
  if (!steward.last_wake_at) return `Last woke: ${wake}`
  const when = ago(steward.last_wake_at, now)
  return `Last woke: ${wake} · ${when === "now" ? "just now" : `${when} ago`}`
}

// authorAwayWords says how long a loop has waited for an author it could not
// tell, and why.
export function authorAwayWords(away: ReviewAuthorAway, now: number): string {
  return [`Away ${ago(away.since, now).replace("now", "since just now")}`, away.why].filter(Boolean).join(": ")
}

// fixWords is what the reconciler did about a loop, and when.
export function fixWords(fix: ReviewLoopFix, now: number): string {
  return `${fix.text} · ${`${ago(fix.at, now)} ago`.replace("now ago", "just now")}`
}

const authorWords: Record<string, string> = {
  working: "working", background: "working in the background", waiting: "waiting for you", idle: "idle", error: "error", stopped: "not running",
}

export function authorState(state: string): string {
  return authorWords[state] ?? state
}

const outcomeWords: Record<string, string> = {
  merged: "Merged", closed: "Closed, not merged", ended: "Ended", idle: "Ended idle", approved: "Approved", stuck: "Ended while stuck", cancelled: "Cancelled",
}

export function outcomeWord(outcome?: string): string {
  return outcomeWords[outcome ?? ""] ?? "Ended"
}
