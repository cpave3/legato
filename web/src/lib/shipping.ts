import { apiFetch } from "./api"
import type { ReviewAuthorAway, ReviewLoopAction, ReviewLoopFix, ReviewRunLayer, ReviewStewardView } from "./workflow"
import { layerStatus, pullText } from "./pullStatus"
import type { CardWork } from "./card-work-types"
import { workLook, type WorkLook } from "./cardWork"
import { stateText } from "./mission"
import type { UntiedThread } from "./workItems"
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
  // The state of the work item it belongs to (LEG-747), with the decision
  // that leads it; also are the loop's own others. None for one that ended,
  // while no state is known, and of an older server.
  work?: CardWork
  // The item is ready to merge, or needs the operator otherwise.
  ready: boolean
  needs_you: boolean
  // Tied to no work item.
  untied?: boolean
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

function isActive(loop: ShippingLoop): boolean {
  return loop.open || loop.phase === "waiting_for_merge"
}

const openLayers = (loop: ShippingLoop) => loop.layers.filter(layer => !layer.state || layer.state === "open")

// layerText is what a layer's pull request waits for, named when the loop
// has several.
function layerText(loop: ShippingLoop, layer: ShippingLayer): string {
  return loop.layers.length > 1 ? `#${layer.number} ${pullText(layerStatus(layer))}` : pullText(layerStatus(layer))
}

// Where a row is listed: by the state of its work item, as the server has it.
const places = ["ready", "needs_you", "untied", "stalled", "moving", "blocked", "", "ended"] as const
export type ShippingPlace = (typeof places)[number]

export function shippingPlace(loop: ShippingLoop): ShippingPlace {
  if (!isActive(loop)) return "ended"
  if (loop.ready) return "ready"
  if (loop.untied) return "untied"
  return places.find(place => place === loop.work?.lane) ?? ""
}

// shippingLook is a row's glyph and tone: its item's lane's, as everywhere.
export function shippingLook(loop: ShippingLoop): Pick<WorkLook, "glyph" | "tone"> {
  if (!isActive(loop)) return { glyph: "■", tone: "plain" }
  return loop.work ? workLook(loop.work) : { glyph: "○", tone: "plain" }
}

// shippingWords leads a row: the state of its work item, that it is tied to
// none, or, of a server that knows no state, its phase.
export function shippingWords(loop: ShippingLoop): string {
  if (!isActive(loop)) return outcomeWord(loop.outcome)
  if (loop.untied) return "Not tied to any work"
  return loop.work ? stateText(loop.work) : phaseWords(loop)
}

// loopThread is a loop as what is tied to a card.
export function loopThread(loop: ShippingLoop): UntiedThread {
  return { kind: "loop", thread_id: loop.loop_id, title: `${loop.repo} ${loop.layers.map(layer => `#${layer.number}`).join(", ")}` }
}

// sortShipping lists loops by place, ready to merge first; within one, as the
// server listed them.
export function sortShipping(loops: ShippingLoop[]): ShippingLoop[] {
  const rank = (loop: ShippingLoop) => places.indexOf(shippingPlace(loop))
  return loops.map((loop, i) => ({ loop, i })).sort((a, b) => rank(a.loop) - rank(b.loop) || a.i - b.i).map(({ loop }) => loop)
}

export type ShippingFilter = "ready" | "needs" | "active" | "ended"

// inFilter says whether a loop is shown under a filter: Ready to merge, Needs
// you (its work item is in Mission Control's Needs you, a merge too), Active (open, or approved and waiting for the merge), Recently
// ended (a loop GitHub says merged or closed among them).
export function inFilter(loop: ShippingLoop, filter: ShippingFilter): boolean {
  switch (filter) {
    case "ready": return loop.ready
    case "needs": return loop.needs_you || loop.ready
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
