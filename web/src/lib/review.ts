import type { PullStatus } from "./pullStatus"
import type { DocumentImage } from "./documentImages"
import { apiFetch } from "./api"
import { textOrEmpty } from "./responseBody"

export type ReviewStatus = "capturing" | "ready" | "reviewed"
export type ReviewRisk = "" | "low" | "medium" | "high" | "unsure"
export type ReviewStepKind = "commit" | "dirty" | "note" | "chapter"

// A queue entry: a ready tour, or a review loop's brief with no ready tour
// to carry it (kind "brief": no tour_id, keyed by loop_id). A tour that
// carries a brief names it too.
export interface ReviewQueueItem {
  kind?: "tour" | "brief"
  task_id: string
  tour_id: string
  name: string
  title: string
  status: ReviewStatus | "brief"
  summary: string
  unreviewed: number
  updated_at: string
  ready_at: string | null
  activity_at: string
  brief_id?: string
  loop_id?: string
  loop_state?: string
  revision?: number
  prs?: number[]
  // How many of the brief's items still need you.
  brief_count?: number
  nothing_needed?: boolean
  // The brief's items by where they stand: no outcome yet, asked and
  // answered since, asked and waiting on the agent, and settled.
  brief_need?: number
  brief_answered?: number
  brief_waiting?: number
  brief_settled?: number
  // The most severe item that needs you.
  brief_top?: { severity: ReviewBriefItem["severity"]; title: string }
  // When the newest question still waiting on the agent was asked.
  brief_asked_at?: string
  // The state of the agent that wrote the loop's pull requests, when one
  // did: working, waiting, idle, or "" when none runs.
  agent_state?: string
  // The loop waits on the brief: Remove leaves it in the queue.
  held?: boolean
}

// The queue entry's key and address: a brief's by its loop, so a later
// revision is the same entry.
export function reviewQueueKey(item: ReviewQueueItem): string {
  return item.kind === "brief" ? `brief:${item.loop_id}` : `tour:${item.tour_id}`
}

export function reviewQueueHref(item: ReviewQueueItem): string {
  return item.kind === "brief" ? `/review/brief/${encodeURIComponent(item.loop_id ?? "")}` : `/review/${encodeURIComponent(item.tour_id)}`
}

export interface ReviewTour {
  id: string
  task_id: string
  name: string
  status: ReviewStatus
  summary: string
  base_sha: string
  head_sha: string
  last_reviewed_sha: string
  ready_at: string | null
  created_at: string
  updated_at: string
}

export interface ReviewStep {
  id: string
  task_id: string
  kind: ReviewStepKind
  commit_sha: string
  files: string
  title: string
  narration: string
  risk: ReviewRisk
  order_hint: number | null
  seq: number
  subtask_id: string
  dirty_fingerprint: string
  reviewed_at: string | null
  orphaned_at: string | null
  created_at: string
  updated_at: string
}

export interface ReviewMessage {
  id: number
  task_id: string
  step_id: string
  kind: "question" | "answer"
  author: "user" | "agent"
  body: string
  delivered_at: string | null
  created_at: string
  // The review brief item a question is about, when it is one.
  brief_item_id?: string
}

export interface ReviewHunkNote {
  id: string
  task_id: string
  step_id: string
  file_path: string
  hunk_anchor: string
  line_start?: number
  line_end?: number
  line_anchor?: string
  body: string
  risk?: "low" | "medium" | "high" | "unsure"
  order_hint?: number
  created_at: string
}

export interface ReviewFinding {
  id: string
  pass_id: string
  step_id?: string
  file_path?: string
  hunk_anchor?: string
  line_start?: number
  line_end?: number
  body: string
  status: "open" | "resolved"
  resolved_at?: string
}

export interface ReviewPassPlan {
  plan_id: string
  revision_id: string
  revision: number
  title: string
  markdown: string
}

export interface ReviewPass {
  id: string
  number: number
  status: "capturing" | "ready" | "reviewed" | "superseded"
  summary: string
  guidance: string
}

export interface ReviewPassView {
  pass: ReviewPass
  captured_plan?: ReviewPassPlan
  steps: ReviewStep[]
  messages: ReviewMessage[]
  hunk_notes: ReviewHunkNote[]
  findings: ReviewFinding[]
  plan_requests: Array<{ id: string; finding_ids: string[]; delivered_at?: string }>
}

export interface ReviewTourView {
  tour: ReviewTour
  passes?: ReviewPassView[]
  steps: ReviewStep[]
  messages: ReviewMessage[]
  hunk_notes: ReviewHunkNote[]
  // The image files the tour's Markdown shows: a step's narration by step
  // ID, a message's body by message ID, a pass's captured plan by pass ID.
  step_images?: Record<string, DocumentImage[]>
  message_images?: Record<number, DocumentImage[]>
  plan_images?: Record<string, DocumentImage[]>
  // The newest review brief of the tour's task: what needs you after its
  // review loop approved.
  brief?: ReviewBrief
}

// A review brief (review brief 1/3): a short list of what needs a person
// after a review loop approved, each item with why and a two-minute check.
export type ReviewBriefKind = "decision" | "irreversible" | "unverified" | "deviation" | "disputed" | "follow_up"
export type ReviewBriefOutcome = "" | "acknowledged" | "asked" | "flagged"
export type ReviewBriefChange = "new" | "changed" | "unchanged" | "resolved"

export interface ReviewBriefAnchor {
  pr: number
  path: string
  start_line: number
  end_line: number
  side?: string
  head_sha?: string
  excerpt?: string
}

export interface ReviewBriefItem {
  id: string
  key: string
  kind: ReviewBriefKind
  kind_label: string
  severity: "high" | "medium" | "low"
  risk: string
  title: string
  why_human: string
  // What the briefer recommends you do, when it says.
  recommendation?: string
  check: string
  source: { type: string; ref?: string; text?: string }
  anchors: ReviewBriefAnchor[]
  change: ReviewBriefChange
  outcome?: ReviewBriefOutcome
  outcome_note?: string
  outcome_at?: string
  loop_item_id?: string
  // The revision where you gave the outcome this item carries over from an
  // earlier brief, its subject unchanged since (LEG-775).
  carried_revision?: number
  // What you did with the item in an earlier revision, when it starts open
  // again: context, not its outcome.
  prior_outcome?: Exclude<ReviewBriefOutcome, "">
  prior_outcome_note?: string
  prior_revision?: number
}

export interface ReviewBrief {
  id: string
  loop_id: string
  task_id?: string
  revision: number
  previous_id?: string
  state: "collecting" | "briefing" | "ready" | "failed" | "stale"
  nothing_needed: boolean
  reason?: string
  repo?: string
  heads: Record<string, string>
  // Where the brief's pull requests stand now, by number.
  pull_requests?: Record<string, PullStatus>
  items: ReviewBriefItem[]
  count: number
  created_at: string
  // The questions asked about the items and the author's answers, each
  // given the item of this brief with its key.
  messages?: ReviewBriefMessage[]
}

export interface ReviewBriefMessage {
  id: number
  kind: "question" | "answer"
  author: "user" | "agent"
  body: string
  delivered_at?: string | null
  created_at: string
  brief_item_id: string
  item_key: string
}

// A review loop's brief as its queue entry opens it (GET
// /api/review/briefs/{loop}).
export interface ReviewBriefEntry {
  loop_id: string
  loop_state: string
  repo: string
  task_id?: string
  title: string
  summary: string
  agent_author: boolean
  prs: { number: number; title?: string; url?: string; branch?: string; base?: string; head?: string; state?: string }[]
  brief: ReviewBrief
  queue_done: boolean
  // The ready tour that carries the brief, when one does.
  tour_id?: string
  // The agent questions go to, when the loop's author is an agent: its
  // task and its state ("working", "waiting", "idle"; "" when none runs).
  agent?: { task_id: string; state: string }
}

// What one pull request of the loop changes at the brief's head.
export interface ReviewBriefLayerDiff {
  pr: number
  title?: string
  base?: string
  head?: string
  files: FileDiff[]
  error?: string
}

const briefEntryPath = (loopId: string) => `/api/review/briefs/${encodeURIComponent(loopId)}`

export async function fetchReviewBriefEntry(baseUrl: string, loopId: string): Promise<ReviewBriefEntry> {
  return expectJSON<ReviewBriefEntry>(await apiFetch(baseUrl, briefEntryPath(loopId)))
}

export async function fetchReviewBriefDiff(baseUrl: string, loopId: string): Promise<ReviewBriefLayerDiff[]> {
  return (await expectJSON<{ layers: ReviewBriefLayerDiff[] }>(await apiFetch(baseUrl, `${briefEntryPath(loopId)}/diff`))).layers
}

// completeReviewBrief takes the loop's brief out of the review queue. With
// items still open it is refused and changes nothing, unless acknowledgeOpen
// names the brief you saw: its open items are acknowledged with it.
export async function completeReviewBrief(baseUrl: string, loopId: string, acknowledgeOpen = ""): Promise<void> {
  await expectOK(await apiFetch(baseUrl, `${briefEntryPath(loopId)}/complete`, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ acknowledge_open: acknowledgeOpen }),
  }))
}

// bulkRemoveReviewBriefs takes loops' briefs out of the review queue; the
// briefs and their loops stay. A brief its loop's gate waits on stays in the
// queue; it returns how many it took out.
export async function bulkRemoveReviewBriefs(baseUrl: string, loopIds: string[]): Promise<number> {
  return (await bulkBriefs<{ removed: number }>(baseUrl, "bulk-remove", loopIds)).removed
}

// restoreReviewBriefs puts loops' briefs back in the review queue after
// Complete or Remove (Undo); it returns how many came back.
export async function restoreReviewBriefs(baseUrl: string, loopIds: string[]): Promise<number> {
  return (await bulkBriefs<{ restored: number }>(baseUrl, "bulk-restore", loopIds)).restored
}

async function bulkBriefs<T>(baseUrl: string, action: string, loopIds: string[]): Promise<T> {
  return expectJSON<T>(await apiFetch(baseUrl, `/api/review/briefs/${action}`, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ loop_ids: loopIds }),
  }))
}

const briefPath = (briefId: string) => `/api/review-briefs/${encodeURIComponent(briefId)}`

// setBriefItemOutcome records what you did with an item: acknowledged,
// asked (the note is the question) or flagged (the note says what to
// change). It answers with the brief.
// An empty outcome reopens an acknowledged item (Undo).
export async function setBriefItemOutcome(baseUrl: string, briefId: string, itemId: string, outcome: ReviewBriefOutcome, note = ""): Promise<ReviewBrief> {
  return expectJSON<ReviewBrief>(await apiFetch(baseUrl, `${briefPath(briefId)}/items/${encodeURIComponent(itemId)}/outcome`, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ outcome, note }),
  }))
}

// postReviewBrief posts the brief to its pull requests as the reviewer App,
// or updates the comments an earlier post made.
export async function postReviewBrief(baseUrl: string, briefId: string): Promise<{ posts: { pr: number; comment_id: number; posted_at: string }[] }> {
  return expectJSON(await apiFetch(baseUrl, `${briefPath(briefId)}/post`, { method: "POST" }))
}

// reviewBriefMarkdown is the brief as Markdown: the review handoff
// packet's export when a tour has a brief.
export async function reviewBriefMarkdown(baseUrl: string, briefId: string): Promise<string> {
  const response = await apiFetch(baseUrl, `${briefPath(briefId)}/markdown`)
  if (!response.ok) await expectOK(response)
  return response.text()
}

export interface ReviewBriefOutcomeCount { kind: string; outcome: string; count: number }

// reviewBriefOutcomeCounts counts brief items since an RFC 3339 time by kind
// and outcome, for Reports.
export async function reviewBriefOutcomeCounts(baseUrl: string, since = ""): Promise<ReviewBriefOutcomeCount[]> {
  const query = since ? `?since=${encodeURIComponent(since)}` : ""
  return (await expectJSON<{ counts: ReviewBriefOutcomeCount[] }>(await apiFetch(baseUrl, `/api/reports/brief-outcomes${query}`))).counts
}

export type DiffLineKind = "ctx" | "add" | "del"

export interface DiffSelection {
  file_path: string
  hunk_anchor: string
  start: number
  end: number
}

export interface DiffLine {
  kind: DiffLineKind
  old_no: number
  new_no: number
  text: string
}

export interface DiffHunk {
  header: string
  anchor: string
  lines: DiffLine[]
}

export interface FileDiff {
  old_path: string
  new_path: string
  status: "modified" | "added" | "deleted" | "renamed" | "binary"
  hunks: DiffHunk[]
}

async function expectJSON<T>(response: Response): Promise<T> {
  if (!response.ok) {
    const message = await textOrEmpty(response)
    throw new Error(message || response.statusText || `Request failed (${response.status})`)
  }
  return response.json() as Promise<T>
}

async function expectOK(response: Response): Promise<void> {
  if (!response.ok) {
    const message = await textOrEmpty(response)
    throw new Error(message || response.statusText || `Request failed (${response.status})`)
  }
}

const tourPath = (tourId: string) => `/api/review/tours/${encodeURIComponent(tourId)}`
const stepPath = (tourId: string, stepId: string) => `${tourPath(tourId)}/steps/${encodeURIComponent(stepId)}`

export function fetchReviewQueue(baseUrl: string, includeCapturing = false): Promise<ReviewQueueItem[]> {
  const query = includeCapturing ? "?include_capturing=true" : ""
  return apiFetch(baseUrl, `/api/review/queue${query}`).then(expectJSON<ReviewQueueItem[]>)
}

export async function bulkDeleteReviews(baseUrl: string, tourIds: string[]): Promise<number> {
  const response = await expectJSON<{ deleted: number }>(await apiFetch(baseUrl, "/api/review/tours/bulk-delete", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ tour_ids: tourIds }),
  }))
  return response.deleted
}

export async function fetchReviewTour(baseUrl: string, tourId: string): Promise<ReviewTourView> {
  return expectJSON<ReviewTourView>(await apiFetch(baseUrl, tourPath(tourId)))
}

export async function syncReviewTour(baseUrl: string, tourId: string): Promise<void> {
  await expectOK(await apiFetch(baseUrl, `${tourPath(tourId)}/sync`, { method: "POST" }))
}

export async function fetchStepDiff(baseUrl: string, tourId: string, stepId: string): Promise<FileDiff[]> {
  return expectJSON<FileDiff[]>(await apiFetch(baseUrl, `${stepPath(tourId, stepId)}/diff`))
}

function postJSON(baseUrl: string, path: string, body?: unknown): Promise<Response> {
  return apiFetch(baseUrl, path, {
    method: "POST",
    ...(body === undefined ? {} : {
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    }),
  })
}

export async function setStepReviewed(baseUrl: string, tourId: string, stepId: string, reviewed: boolean): Promise<void> {
  await expectOK(await postJSON(baseUrl, `${stepPath(tourId, stepId)}/reviewed`, { reviewed }))
}

export async function askReviewQuestion(baseUrl: string, tourId: string, stepId: string, text: string, selection?: DiffSelection | null): Promise<string | undefined> {
  const response = await postJSON(baseUrl, `${stepPath(tourId, stepId)}/question`, {
    text,
    ...(selection ? { selection } : {}),
  })
  if (!response.ok) {
    await expectOK(response)
    return undefined
  }
  const result = await response.json().catch(() => ({})) as { warning?: string }
  return result.warning
}

export async function createReviewFinding(baseUrl: string, tourId: string, body: string, stepId: string, selection?: DiffSelection | null): Promise<ReviewFinding> {
  return expectJSON<ReviewFinding>(await postJSON(baseUrl, `${tourPath(tourId)}/findings`, {
    body,
    selection: {
      step_id: stepId,
      ...(selection ? {
        file_path: selection.file_path,
        hunk_anchor: selection.hunk_anchor,
        line_start: selection.start + 1,
        line_end: selection.end + 1,
      } : {}),
    },
  }))
}

export async function requestFollowUpPlan(baseUrl: string, tourId: string, findingIds: string[]): Promise<string | undefined> {
  const response = await postJSON(baseUrl, `${tourPath(tourId)}/request-plan`, { finding_ids: findingIds })
  const result = await expectJSON<{ warning?: string }>(response)
  return result.warning
}

export async function regenerateReview(baseUrl: string, tourId: string, feedback: string): Promise<void> {
  await expectOK(await postJSON(baseUrl, `${tourPath(tourId)}/regenerate`, { feedback }))
}

export async function completeReview(baseUrl: string, tourId: string): Promise<void> {
  await expectOK(await postJSON(baseUrl, `${tourPath(tourId)}/complete`))
}

export async function deleteReview(baseUrl: string, tourId: string): Promise<void> {
  await expectOK(await apiFetch(baseUrl, tourPath(tourId), { method: "DELETE" }))
}
