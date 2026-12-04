import { apiFetch } from "./api"
import { serverError } from "./responseBody"

// Designs (LEG-768): canvases of HTML frames an agent submits, which the
// operator pins comments to and decides. A frame's files come from the
// design content origin, never from Legato's own (D4).

export type DesignStatus = "proposed" | "changes_requested" | "approved" | "rejected" | "completed"

export interface DesignListItem {
  design_id: string
  task_id: string
  name: string
  title: string
  summary: string
  status: DesignStatus
  revision: number
  frames: number
  open_comments: number
  thumbnail_url?: string
  updated_at: string
}

export interface DesignList { designs: DesignListItem[]; content_origin: string }

// A workflow gate that waits on a design (LEG-780): its run and question.
export interface DesignGate {
  run_id: string
  run_title: string
  step: string
  title: string
  options: string[]
}

// A design on the Designs page (GET /api/designs?all=true, LEG-792): its
// task's key and title, and its group (waiting for the operator, changed in
// the last 7 days, or older).
export interface DesignPageItem extends DesignListItem {
  task_key: string
  task_title: string
  task_archived?: boolean
  group: "waiting" | "recent" | "older"
  gate?: DesignGate
}

export interface DesignPage { designs: DesignPageItem[]; content_origin: string }

export interface Design {
  id: string
  task_id: string
  name: string
  title: string
  summary: string
  status: DesignStatus
  latest_revision: number
  approved_at?: string
  rejected_at?: string
  completed_at?: string
  created_at: string
  updated_at: string
}

export interface DesignRevision { id: string; design_id?: string; revision: number; bytes: number; created_at: string }

export interface DesignFrame {
  id: string
  name: string
  entry: string
  width: number
  height: number
  thumbnail?: string
  // Short Markdown the agent wrote about the frame, shown beside it (LEG-779).
  note?: string
  url: string
  thumbnail_url?: string
}

// A row of frames with a title, and a note, above it (LEG-779).
export interface DesignSection {
  id: string
  title: string
  note?: string
  frames: string[]
}

export interface DesignComment {
  id: string
  design_id?: string
  revision_id: string
  revision: number
  frame_id?: string
  x?: number
  y?: number
  viewport_w?: number
  viewport_h?: number
  hint_selector?: string
  hint_text?: string
  body: string
  submitted_at?: string
  resolved_at?: string
  created_at: string
  updated_at?: string
}

export interface DesignView {
  design: Design
  revision: DesignRevision
  // Absent for a design whose frames are one row.
  sections?: DesignSection[]
  frames: DesignFrame[]
  files: { path: string; size: number; content_type: string }[]
  revisions: DesignRevision[]
  comments: DesignComment[]
  // "" when the content origin is not running: the frames cannot show.
  content_origin: string
}

export interface DesignCommentInput {
  revision: number
  frame_id?: string
  x?: number
  y?: number
  viewport_w?: number
  viewport_h?: number
  hint_selector?: string
  hint_text?: string
  body: string
}

export type DesignAction = "request-changes" | "approve" | "reject" | "reopen"

async function json<T>(response: Response): Promise<T> {
  if (!response.ok) throw await serverError(response)
  return response.json() as Promise<T>
}

const path = (id: string) => `/api/designs/${encodeURIComponent(id)}`
const send = (baseUrl: string, target: string, body: unknown, method = "POST") =>
  apiFetch(baseUrl, target, { method, headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) })

export const fetchTaskDesigns = async (baseUrl: string, taskId: string) =>
  json<DesignList>(await apiFetch(baseUrl, `/api/tasks/${encodeURIComponent(taskId)}/designs`))

// Every design, grouped for the Designs page.
export const fetchAllDesigns = async (baseUrl: string) =>
  json<DesignPage>(await apiFetch(baseUrl, "/api/designs?all=true"))

export const fetchDesign = async (baseUrl: string, id: string, revision = 0) =>
  json<DesignView>(await apiFetch(baseUrl, `${path(id)}${revision > 0 ? `?revision=${revision}` : ""}`))

export const addDesignComment = async (baseUrl: string, id: string, input: DesignCommentInput) =>
  json<DesignComment>(await send(baseUrl, `${path(id)}/comments`, input))

export const updateDesignComment = async (baseUrl: string, id: string, commentId: string, change: { body?: string; resolved?: boolean }) =>
  json<DesignComment>(await send(baseUrl, `${path(id)}/comments/${encodeURIComponent(commentId)}`, change, "PATCH"))

export const designAction = async (baseUrl: string, id: string, action: DesignAction) =>
  json<{ status: string; warning?: string }>(await apiFetch(baseUrl, `${path(id)}/${action}`, { method: "POST" }))

/** The decisions a design's status allows, in the order the bar shows them. */
export function designActions(status: DesignStatus): DesignAction[] {
  switch (status) {
    case "proposed": return ["reject", "request-changes", "approve"]
    case "changes_requested": return ["reject"]
    case "rejected": return ["reopen"]
    default: return []
  }
}

/** Where a point lies in a box, as fractions 0..1 of its width and height. */
export function pinFraction(clientX: number, clientY: number, box: { left: number; top: number; width: number; height: number }): { x: number; y: number } {
  const clamp = (v: number) => Math.min(1, Math.max(0, v))
  const round = (v: number) => Math.round(v * 10000) / 10000
  return {
    x: round(clamp(box.width > 0 ? (clientX - box.left) / box.width : 0)),
    y: round(clamp(box.height > 0 ? (clientY - box.top) / box.height : 0)),
  }
}

export interface DesignHint { selector: string; text: string }

export const HINT_TIMEOUT_MS = 500
const HINT_MAX = 300

let hintSeq = 0

/**
 * Asks a frame what is at a point. The answer is the frame's own word, so it
 * counts only from that frame's window, for this question, within the
 * timeout; it is clipped and only ever shown as text. null when none came.
 */
export function requestDesignHint(frame: Window | null | undefined, x: number, y: number, timeoutMs = HINT_TIMEOUT_MS): Promise<DesignHint | null> {
  if (!frame) return Promise.resolve(null)
  const id = `hint-${Date.now()}-${++hintSeq}`
  return new Promise(resolve => {
    const done = (hint: DesignHint | null) => {
      window.clearTimeout(timer)
      window.removeEventListener("message", onMessage)
      resolve(hint)
    }
    const onMessage = (event: MessageEvent) => {
      if (event.source !== frame) return
      const data = event.data as { type?: unknown; id?: unknown; selector?: unknown; text?: unknown } | null
      if (!data || typeof data !== "object" || data.type !== "legato-design-hint-reply" || data.id !== id) return
      const clip = (v: unknown) => (typeof v === "string" ? v : "").replace(/\s+/g, " ").trim().slice(0, HINT_MAX)
      done({ selector: clip(data.selector), text: clip(data.text) })
    }
    const timer = window.setTimeout(() => done(null), timeoutMs)
    window.addEventListener("message", onMessage)
    try {
      frame.postMessage({ type: "legato-design-hint", id, x, y }, "*")
    } catch {
      done(null)
    }
  })
}
