import { apiFetch } from "./api"
import { linkPR } from "./board"

// Work items as the state engine serves them (GET /api/work-items): the page
// draws what it says and works out no state. See docs/ai/work-items.md § API.

export type WorkLane = "needs_you" | "stalled" | "blocked" | "moving" | "done"

export interface WorkDecision {
  id: string
  kind: string
  verb: string
  target: string
  reason: string
  since?: string
  last_known?: boolean
  // The acts of one that is more than one.
  choices?: WorkChoice[]
  // What they, or its one act, are taken on.
  on?: WorkActOn
  // What was pressed of it that the truth has not caught up with.
  waiting?: WorkWaiting
}

export interface WorkChoice { id: string; label: string }

// A step of a run, a review loop, an agent, or the request id.
export interface WorkActOn { task_id?: string; slot?: string; run_id?: string; step?: string; loop_id?: string; id?: string }

export interface WorkWaiting { id: number; since: string; until: string; text: string; choice?: string }

// Something an item waits for; id a declared one's.
export interface WorkCondition {
  id?: number
  predicate: string
  target: string
  label?: string
  source?: string
  declared_by?: string
  reason?: string
  on?: string
  answer?: string
  last_known?: boolean
  of?: { task_id: string; key: string }
}

export interface WorkUnblocked {
  task_id: string
  key: string
  title?: string
  state: string
  lane: string
  direct: boolean
}

export interface WorkUnblocks {
  count: number
  items: WorkUnblocked[]
}

export interface WorkStall {
  rule: string
  since: string
  healing?: { try: number; of: number; next_at: string }
  nudge?: { label: string; nudges: number; offered: boolean; again_at?: string }
}

export interface WorkItem {
  task_id: string
  key: string
  title?: string
  column?: string
  state: string
  lane: WorkLane
  reason?: string
  rule: string
  pass?: number
  last_progress_at?: string
  // The first of its clocks to be half way to a stall: since when it runs,
  // and when it is half way.
  slow?: { since: string; at: string }
  conditions?: WorkCondition[]
  stall?: WorkStall
  decision?: WorkDecision
  also?: WorkDecision[]
  unblocks: WorkUnblocks
  // The sources of its facts past their budgets.
  behind: string[]
  worker?: { instance_id: string; name: string; as_of?: string }
  revision?: number
  as_of: string
}

export interface WorkSource {
  name: string
  of?: string
  read_at?: string
  behind?: boolean
}

export interface WorkBlockGroup {
  predicate: string
  target: string
  label: string
  of?: { task_id: string; key: string; title?: string; state?: string; lane?: string }
  unblocks: WorkUnblocks
}

export interface UntiedThread {
  kind: string
  thread_id: string
  title?: string
  since?: string
}

export interface WorkLoad {
  working: number
  background: number
  reviewers?: { working: number; background: number }
  memory?: { total_bytes: number; available_bytes: number }
  load_average?: { one: number }
  cpus?: number
}

export interface WorkView {
  as_of?: string
  revision: number
  sources: WorkSource[]
  lanes: Record<string, number>
  needs_you: { min: number; max: number; certain: boolean; items: string[]; may_need_you: string[]; next?: { task_id: string; key: string; text: string } }
  items: WorkItem[]
  blocked: WorkBlockGroup[]
  untied: UntiedThread[]
  parked: number
  // Those of them whose card is in Doing or Review.
  parked_started: number
  load?: WorkLoad
}

// WorkItemsError is a refusal, in the server's words; item is how the item is
// now, of an act on a decision that no longer holds.
export class WorkItemsError extends Error {
  status: number
  item?: WorkItem
  constructor(message: string, status: number, item?: WorkItem) {
    super(message)
    this.status = status
    this.item = item
  }
}

// request calls the work item API.
export async function request(baseUrl: string, path: string, init?: RequestInit): Promise<unknown> {
  const response = await apiFetch(baseUrl, path, init)
  const body: unknown = await response.json().catch((cause: unknown) => ({ error: `The answer could not be read (${response.status}): ${String(cause)}` }))
  if (response.ok) return body
  const refused = body as { error?: string; item?: WorkItem }
  throw new WorkItemsError(refused.error ?? `The request failed (${response.status})`, response.status, refused.item)
}

export const fetchWorkItems = (baseUrl: string) => request(baseUrl, "/api/work-items") as Promise<WorkView>

export function send(baseUrl: string, method: "POST" | "DELETE", path: string, body?: unknown) {
  return request(baseUrl, path, {
    method,
    ...(body === undefined ? {} : { headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }),
  })
}

// nudgeWorkItem does the one thing that fits a stalled item.
export function nudgeWorkItem(baseUrl: string, taskId: string) {
  return send(baseUrl, "POST", `/api/work-items/${encodeURIComponent(taskId)}/nudge`)
}

// tieThread ties a thread that is tied to no work to a card: a pull request
// is linked to it, as from the board.
export async function tieThread(baseUrl: string, thread: UntiedThread, taskId: string) {
  const pr = /^([^/]+)\/(.+)#(\d+)$/.exec(thread.thread_id)
  if (thread.kind === "pr" && pr) return linkPR(baseUrl, taskId, { owner: pr[1], repo: pr[2], pr_number: Number(pr[3]) })
  return send(baseUrl, "POST", `/api/work-items/${encodeURIComponent(taskId)}/threads`, { kind: thread.kind, thread_id: thread.thread_id })
}
