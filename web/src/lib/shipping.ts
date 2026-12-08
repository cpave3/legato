import { apiFetch } from "./api"
import type { ReviewAuthorAway, ReviewLoopAction, ReviewLoopFix, ReviewRunLayer, ReviewStewardView } from "./workflow"
import type { CardWork } from "./card-work-types"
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
  // state is reeve while the author waits on the Reeve's answer, since
  // reeve_since; reeve_wait is unanswered once the Reeve has not answered
  // in time and the operator is asked (LEG-1026), else waiting.
  author?: { task: string; title?: string; state: string; reeve_since?: string; reeve_wait?: "waiting" | "unanswered" }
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
  // The loop's passes, first first, and its newest brief while things of it
  // wait for the operator (LEG-788).
  passes?: ShippingPass[]
  brief?: ShippingBrief
  // Ended loops of the same card and repository this newer loop replaced
  // (LEG-787: a run again on the card's pull requests keeps a loop of its
  // own), newest first; listed on this row, never as rows.
  replaced?: ShippingReplaced[]
}

export type ShippingReplaced = { loop_id: string; run_id?: string; link: string; outcome?: string; summary: string; closed_at?: string; prs: number[] }

// A pass of a loop: the head it reviewed, its verdict and what it found.
// head is the review checkout's (a stack's top), heads each pull request's
// head the pass pinned, by number.
export type ShippingPass = { pass: number; state: string; verdict?: string; head?: string; heads?: Record<string, string>; findings?: number; blocking?: number; started_at?: string; ended_at?: string }

// A brief that waits for the operator: how many things, the first of them,
// and where to work through it.
export type ShippingBrief = { id: string; link: string; pending: number; items: { kind: string; severity?: string; title: string }[] }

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

export function isActive(loop: ShippingLoop): boolean {
  return loop.open || loop.phase === "waiting_for_merge"
}

export const openLayers = (loop: ShippingLoop) => loop.layers.filter(layer => !layer.state || layer.state === "open")

// loopThread is a loop as what is tied to a card.
export function loopThread(loop: ShippingLoop): UntiedThread {
  return { kind: "loop", thread_id: loop.loop_id, title: `${loop.repo} ${loop.layers.map(layer => `#${layer.number}`).join(", ")}` }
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

// authorAwayWords says how long a loop has waited for an author it could not
// tell, and why.
export function authorAwayWords(away: ReviewAuthorAway, now: number): string {
  return [`Away ${ago(away.since, now).replace("now", "since just now")}`, away.why].filter(Boolean).join(": ")
}

// fixWords is what the reconciler did about a loop, and when.
export function fixWords(fix: ReviewLoopFix, now: number): string {
  return `${fix.text} · ${`${ago(fix.at, now)} ago`.replace("now ago", "just now")}`
}

const outcomeWords: Record<string, string> = {
  merged: "Merged", closed: "Closed, not merged", ended: "Ended", idle: "Ended idle", approved: "Approved", stuck: "Ended while stuck", cancelled: "Cancelled",
}

export function outcomeWord(outcome?: string): string {
  return outcomeWords[outcome ?? ""] ?? "Ended"
}

// replacedWords says of an ended loop a newer one replaced how it ended, on
// which pull requests, and when.
export function replacedWords(loop: ShippingReplaced, now: number): string {
  const when = loop.closed_at ? ago(loop.closed_at, now) : ""
  const prs = loop.prs.map(number => `#${number}`).join(", ")
  return ["Replaced an earlier loop: " + (loop.summary || outcomeWord(loop.outcome)), prs, when && (when === "now" ? "just now" : `${when} ago`)].filter(Boolean).join(" · ")
}
