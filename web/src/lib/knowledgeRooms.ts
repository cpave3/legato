// Knowledge rooms (LEG-1048): a page of the knowledge base edited live by
// the operator and an agent. The server keeps the room's text and an
// ordered log of CodeMirror change sets; each editor speaks the
// @codemirror/collab protocol to it over the room's WebSocket. See
// docs/ai/knowledge.md § Rooms.

import { ChangeSet, type EditorState, type Transaction, type TransactionSpec } from "@codemirror/state"
import { getSyncedVersion, receiveUpdates, sendableUpdates } from "@codemirror/collab"
import { apiFetch } from "./api"
import { getToken } from "./auth"
import { ok, okJSON } from "./responseBody"
import { ago } from "./workflowView"

// RoomConnection is how an editor's socket to its room stands.
export type RoomConnection = "connecting" | "live" | "reconnecting" | "closed"

// saveWords is what a room's header says of its saving, with the chip's
// tone.
export function saveWords(state: KnowledgeRoomState, connection: RoomConnection, now: number): { text: string; tone: "idle" | "needs" | "error" | "notice" | "done" } {
  if (connection === "closed") return { text: "Room closed", tone: "idle" }
  if (connection === "reconnecting") return { text: "Reconnecting…", tone: "needs" }
  if (state.save_error) return { text: "Not saved", tone: "error" }
  if (state.closing) return { text: "Saving and closing…", tone: "notice" }
  if (!state.saved) return { text: "Saving…", tone: "notice" }
  if (state.saved_at) {
    const since = ago(state.saved_at, now)
    return { text: since === "now" ? "Saved just now" : `Saved ${since} ago`, tone: "done" }
  }
  return { text: "Saved", tone: "done" }
}

export interface KnowledgeRoomState {
  saved: boolean
  saved_version: number
  saved_at?: string
  outside_at?: string
  save_error?: string
  closing?: boolean
  // The task whose agent the room is paired with, whether that agent runs
  // now, its tool and its title.
  paired_task?: string
  paired_running?: boolean
  paired_kind?: string
  paired_title?: string
}

export interface KnowledgeRoom extends KnowledgeRoomState {
  id: string
  path: string
  title: string
  version: number
  text: string
  tags: string[]
  frontmatter?: Record<string, unknown>
  frontmatter_error?: string
}

export interface KnowledgeRoomSummary extends KnowledgeRoomState {
  id: string
  path: string
  title: string
  version: number
  updated_at: string
  seen_at: string
}

export interface KnowledgePageHit {
  path: string
  title: string
  tags: string[]
  snippet: string
  updated: string
  version: string
  conflicted: boolean
}

// Who made an update: the operator (in any editor), the room's agent, or
// a change made to the file outside the room (Obsidian).
export type RoomAuthorKind = "operator" | "agent" | "outside"

export interface RoomUpdate {
  version: number
  client_id: string
  author_kind: RoomAuthorKind | string
  author?: string
  changes: unknown
}

// RoomOut is a message from the room; RoomIn one to it.
export type RoomOut =
  | { type: "updates"; updates: RoomUpdate[] }
  | { type: "pushed"; accepted: boolean; version: number }
  | { type: "state"; state: KnowledgeRoomState; version?: number }
  | { type: "closed" }
  | { type: "error"; error: string }

export type RoomIn =
  | { type: "push"; version: number; updates: { client_id: string; changes: unknown }[] }
  | { type: "pull"; version: number }

// roomPagePath is the room page's address for a knowledge page: its folders
// kept as the route's path, each name escaped, without .md (the service
// worker does not serve the app for an address that looks like a file;
// the server finds a page with or without it).
export function roomPagePath(pagePath: string): string {
  return "/knowledge/room/" + pagePath.replace(/\.md$/i, "").split("/").map(encodeURIComponent).join("/")
}

// roomSocketUrl is a room's WebSocket on the server at baseUrl ("" for
// this page's own), from the version the editor loaded.
export function roomSocketUrl(baseUrl: string, roomId: string, version: number, token: string | null): string {
  let base = `${window.location.protocol === "https:" ? "wss:" : "ws:"}//${window.location.host}`
  if (baseUrl) {
    try {
      const parsed = new URL(baseUrl)
      base = `${parsed.protocol === "https:" ? "wss:" : "ws:"}//${parsed.host}`
    } catch {
      base = `ws://${baseUrl}`
    }
  }
  const params = new URLSearchParams({ version: String(version) })
  if (token) params.set("token", token)
  return `${base}/api/knowledge/rooms/${encodeURIComponent(roomId)}/socket?${params}`
}

export function roomSocketUrlFor(baseUrl: string, roomId: string, version: number): string {
  return roomSocketUrl(baseUrl, roomId, version, getToken(baseUrl || undefined))
}

export async function fetchKnowledgePages(baseUrl: string, query: string): Promise<KnowledgePageHit[]> {
  const params = new URLSearchParams({ q: query, limit: "30" })
  const body = await okJSON<{ pages: KnowledgePageHit[] }>(await apiFetch(baseUrl, `/api/knowledge/pages?${params}`))
  return body.pages ?? []
}

export async function fetchKnowledgeRooms(baseUrl: string): Promise<KnowledgeRoomSummary[]> {
  const body = await okJSON<{ rooms: KnowledgeRoomSummary[] }>(await apiFetch(baseUrl, "/api/knowledge/rooms"))
  return body.rooms ?? []
}

// openKnowledgeRoom opens a page's room, or joins the one open.
export async function openKnowledgeRoom(baseUrl: string, path: string): Promise<KnowledgeRoom> {
  return okJSON<KnowledgeRoom>(await apiFetch(baseUrl, "/api/knowledge/rooms", {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ path }),
  }))
}

// closeKnowledgeRoom asks the room to save and close.
export async function closeKnowledgeRoom(baseUrl: string, roomId: string): Promise<void> {
  await ok(await apiFetch(baseUrl, `/api/knowledge/rooms/${encodeURIComponent(roomId)}`, { method: "DELETE" }))
}

export interface RoomSyncOptions {
  send: (msg: RoomIn) => void
  getState: () => EditorState
  dispatch: (tr: TransactionSpec | Transaction) => void
  // onRemote is told where another writer's update landed in the new text.
  onRemote?: (kind: string, ranges: { from: number; to: number }[], author?: string) => void
}

// RoomSync keeps an editor's collab state in step with its room: it pushes
// local edits one push at a time, applies the room's updates in order
// (confirming its own, rebasing what it has not sent over the others), and
// pulls when it finds a gap or a push is turned away.
export class RoomSync {
  private inFlight = false
  // awaiting is the version the room took our last push at: until the
  // editor has it, those updates stay sendable but are not sent again.
  private awaiting = -1
  // receiving is true while the room's updates are being applied: the
  // editor's own changes are pushed once they all are.
  private receiving = false

  private readonly opts: RoomSyncOptions

  constructor(opts: RoomSyncOptions) {
    this.opts = opts
  }

  // flush pushes what the editor has not sent, when nothing is on its way.
  flush(): void {
    if (this.inFlight || this.receiving) return
    const state = this.opts.getState()
    const version = getSyncedVersion(state)
    if (this.awaiting > version) return
    this.awaiting = -1
    const updates = sendableUpdates(state)
    if (updates.length === 0) return
    this.inFlight = true
    this.opts.send({ type: "push", version, updates: updates.map(u => ({ client_id: u.clientID, changes: u.changes.toJSON() })) })
  }

  handle(msg: RoomOut): void {
    switch (msg.type) {
      case "pushed":
        this.inFlight = false
        if (msg.accepted) {
          this.awaiting = msg.version
        } else {
          this.opts.send({ type: "pull", version: getSyncedVersion(this.opts.getState()) })
        }
        return
      case "updates":
        this.receiving = true
        try {
          this.receive(msg.updates)
        } finally {
          this.receiving = false
        }
        this.flush()
        return
    }
  }

  private receive(updates: RoomUpdate[]): void {
    for (const u of updates) {
      const state = this.opts.getState()
      const version = getSyncedVersion(state)
      if (u.version <= version) continue
      if (u.version !== version + 1) {
        this.opts.send({ type: "pull", version })
        return
      }
      const changes = ChangeSet.fromJSON(u.changes)
      const tr = receiveUpdates(state, [{ changes, clientID: u.client_id }])
      this.opts.dispatch(tr)
      if (tr.docChanged && this.opts.onRemote) {
        const ranges: { from: number; to: number }[] = []
        tr.changes.iterChangedRanges((_fromA, _toA, fromB, toB) => ranges.push({ from: fromB, to: toB }))
        this.opts.onRemote(u.author_kind, ranges, u.author)
      }
    }
  }
}

// pairKnowledgeRoom pairs a room with a task's running agent, which is told
// how to edit it; it gives the room as it is then.
export async function pairKnowledgeRoom(baseUrl: string, roomId: string, taskId: string): Promise<KnowledgeRoom> {
  return okJSON<KnowledgeRoom>(await apiFetch(baseUrl, `/api/knowledge/rooms/${encodeURIComponent(roomId)}/agent`, {
    method: "PUT", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ task_id: taskId }),
  }))
}

export async function unpairKnowledgeRoom(baseUrl: string, roomId: string): Promise<void> {
  await ok(await apiFetch(baseUrl, `/api/knowledge/rooms/${encodeURIComponent(roomId)}/agent`, { method: "DELETE" }))
}

// RoomAgentChoice is a running agent the operator can pair a room with.
export interface RoomAgentChoice {
  task_id: string
  title: string
  activity: string
}

// fetchPairableAgents lists the running agents a room can be paired with:
// not the Reeve's, not an eval's.
export async function fetchPairableAgents(baseUrl: string): Promise<RoomAgentChoice[]> {
  const agents = await okJSON<(RoomAgentChoice & { status: string; reeve?: boolean; eval?: boolean; slot?: string })[]>(await apiFetch(baseUrl, "/api/agents?view=compact&status=running"))
  return (agents ?? []).filter(a => a.status === "running" && !a.reeve && !a.eval && (!a.slot || a.slot === "main"))
}

// startRoomAgent starts a new agent with the spawn defaults, for a room,
// and gives its task.
export async function startRoomAgent(baseUrl: string, title: string): Promise<string> {
  const body = await okJSON<{ task_id?: string }>(await apiFetch(baseUrl, "/api/agents/spawn", {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ title }),
  }))
  if (!body.task_id) throw new Error("the agent started without a task")
  return body.task_id
}

// resumeRoomAgent starts a task's agent again, resuming its conversation.
export async function resumeRoomAgent(baseUrl: string, taskId: string): Promise<void> {
  await ok(await apiFetch(baseUrl, `/api/tasks/${encodeURIComponent(taskId)}/agent`, {
    method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ session_policy: "resume" }),
  }))
}
