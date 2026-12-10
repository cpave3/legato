// Knowledge rooms (LEG-1048): a page of the knowledge base edited live by
// the operator and an agent. The server keeps the room's text and an
// ordered log of CodeMirror change sets; each editor speaks the
// @codemirror/collab protocol to it over the room's WebSocket. See
// docs/ai/knowledge.md § Rooms.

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
  // url opens the page in Obsidian.
  url?: string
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

// RoomVoice is what the room's microphone heard: listening, off, speech,
// partial (the words so far), heard (sent to the agent; to_text_ms from
// the end of speech to its text) or failed (text says why); mic_failed is
// the page's own: the microphone could not start or stopped.
export interface RoomVoice {
  kind: "listening" | "off" | "speech" | "partial" | "heard" | "failed" | string
  text?: string
  to_text_ms?: number
}

// RoomOut is a message from the room; RoomIn one to it.
export type RoomOut =
  | { type: "updates"; updates: RoomUpdate[] }
  | { type: "pushed"; accepted: boolean; version: number }
  | { type: "state"; state: KnowledgeRoomState; version?: number }
  | { type: "voice"; voice: RoomVoice }
  | { type: "closed" }
  | { type: "error"; error: string }

export type RoomIn =
  | { type: "push"; version: number; updates: { client_id: string; changes: unknown }[] }
  | { type: "pull"; version: number }
  | { type: "voice"; on: boolean }
  | { type: "selection"; from: number; to: number; version: number }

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

// roomExists says whether a room is still open: false for a room that has
// closed (404); any other failure is thrown.
export async function roomExists(baseUrl: string, roomId: string): Promise<boolean> {
  const res = await apiFetch(baseUrl, `/api/knowledge/rooms/${encodeURIComponent(roomId)}`)
  if (res.status === 404) return false
  await ok(res)
  return true
}

// closeKnowledgeRoom asks the room to save and close.
export async function closeKnowledgeRoom(baseUrl: string, roomId: string): Promise<void> {
  await ok(await apiFetch(baseUrl, `/api/knowledge/rooms/${encodeURIComponent(roomId)}`, { method: "DELETE" }))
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

// voiceWords is what the room's voice line says of what the microphone
// heard last; "" for nothing to say.
export function voiceWords(voice: RoomVoice | null, micOn: boolean): string {
  if (!voice) return micOn ? "Starting the microphone…" : ""
  switch (voice.kind) {
    case "listening": return "Listening. Speak to the agent; it hears each pause."
    case "speech": return "Listening…"
    case "partial": return voice.text ? `“${voice.text}…”` : "Listening…"
    case "heard": return `Sent: “${voice.text ?? ""}”`
    case "failed": return `Not sent: ${voice.text ?? "the microphone failed"}`
    case "unavailable": return `The microphone is off: ${voice.text ?? "this Legato cannot listen"}`
    case "mic_failed": return `The microphone is off: ${voice.text ?? "it failed"}`
    default: return ""
  }
}

// latencyWords is the time from the end of speech to the agent's first
// edit after it, as the voice line says it.
export function latencyWords(ms: number): string {
  return `First edit ${(ms / 1000).toFixed(1)} s after you stopped speaking`
}

// markLabel names who changed a range: the paired agent (by name), an
// agent outside the room (by its task), Obsidian, or another editor.
export function markLabel(kind: string, author: string | undefined, agentName: string): string {
  if (kind === "agent") return `Changed by ${agentName || "the agent"}`
  if (kind === "outside") return author ? `Changed outside the room by agent ${author}` : "Changed outside Legato, in Obsidian"
  if (kind === "operator") return "Changed in another editor"
  return "Changed"
}
