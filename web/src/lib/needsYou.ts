import { apiFetch } from "./api"
import type { AttentionAction, AttentionItem } from "./attention"

// The tone of an item's kind: the colour of its word and icon. Colour is
// never the only cue: the kind's word and its own icon say it too.
export type NeedsYouTone = "needs" | "question" | "error" | "done" | "plain"

// The kinds an item of the needs-you rail is drawn as, each with its own
// word and icon (lucide names, resolved by the row).
export type NeedsYouKind =
  | "approval" | "action" | "question" | "done" | "other"
  | "waiting" | "error" | "failed" | "gate" | "plan" | "review" | "merge" | "legato"

export const needsYouKinds: Record<NeedsYouKind, { word: string; tone: NeedsYouTone }> = {
  approval: { word: "Approval", tone: "needs" },
  action: { word: "Action", tone: "needs" },
  question: { word: "Question", tone: "question" },
  done: { word: "Done", tone: "done" },
  other: { word: "Note", tone: "plain" },
  waiting: { word: "Waiting", tone: "needs" },
  error: { word: "Error", tone: "error" },
  failed: { word: "Failed", tone: "error" },
  gate: { word: "Gate", tone: "needs" },
  plan: { word: "Plan", tone: "question" },
  review: { word: "Review", tone: "done" },
  merge: { word: "Merge", tone: "error" },
  legato: { word: "Legato", tone: "plain" },
}

// How each signal kind is drawn; any other is Legato's.
const signalKinds: Partial<Record<string, NeedsYouKind>> = {
  approval: "approval",
  operator_action: "action",
  operator_question: "question",
  operator_done: "done",
  operator_other: "other",
  agent_waiting: "waiting",
  workflow_agent_asks: "waiting",
  workflow_waiting_agent: "waiting",
  workflow_review_author: "waiting",
  workflow_review_steward: "waiting",
  workflow_review_idle: "waiting",
  agent_error: "error",
  workflow_failed: "failed",
  workflow_paused: "failed",
  workflow_trigger_failed: "failed",
  handoff_failed: "failed",
  restart_rolled_back: "failed",
  workflow_manual_gate: "gate",
  workflow_gate: "gate",
  workflow_trigger_input: "gate",
  workflow_trigger_confirmation: "gate",
  workflow_trigger_loop_stop: "gate",
  workflow_review_stuck: "gate",
  plan_decision: "plan",
  review_ready: "review",
  handoff_done: "review",
  workflow_review_brief: "review",
  pr_merge_blocked: "merge",
  pr_needs_you: "merge",
  workflow_merge_waiting: "merge",
  argus_case: "merge",
  argus_needs_you: "merge",
}

// needsYouKind is how an Attention item is drawn, from its signal kind.
export function needsYouKind(item: Pick<AttentionItem, "signal_kind">): NeedsYouKind {
  return signalKinds[item.signal_kind] ?? "legato"
}

// The how of an item: what the operator runs (a copy action) or opens (a
// navigate action with an address of its own, Open link).
export function itemHow(item: Pick<AttentionItem, "actions">): { copy?: AttentionAction; link?: AttentionAction } {
  const actions = item.actions ?? []
  return {
    copy: actions.find((action) => action.kind === "copy"),
    link: actions.find((action) => action.id === "open_link" && action.kind === "navigate" && action.href),
  }
}

// The task an item is about, which the rail marks "this agent" on that
// agent's page.
export function itemAgent(item: Pick<AttentionItem, "navigation" | "task_id">): string | undefined {
  if (item.navigation?.kind === "agent") return item.navigation.target
  return item.task_id
}

// The rail's view of Attention: what needs the operator and alerts, of the
// groups its settings show, newest first, each with its rail_group; how many
// groups are hidden, and how many FYI items are on the Attention page only.
export interface RailView {
  items: AttentionItem[]
  hidden: number
  // Absent from an older server.
  fyi?: number
  // The groups switched off, as web.rail.<group> names them.
  hiddenNames: string[]
  // How long the phone's sheet stays closed once closed (web.rail.snooze);
  // absent from an older server.
  snoozeSeconds?: number
}

export async function fetchRailAttention(baseUrl: string): Promise<RailView> {
  const resp = await apiFetch(baseUrl, "/api/attention?view=rail")
  if (!resp.ok) throw new Error(await resp.text())
  const body = await resp.json() as { items?: AttentionItem[]; hidden_groups?: number; fyi?: number; hidden_names?: string[]; snooze_seconds?: number }
  return { items: newestFirst(body.items ?? []), hidden: body.hidden_groups ?? 0, fyi: body.fyi ?? 0, hiddenNames: body.hidden_names ?? [], snoozeSeconds: body.snooze_seconds }
}

// newestFirst orders items by when they last changed, the newest first.
export function newestFirst(items: AttentionItem[]): AttentionItem[] {
  return [...items].sort((a, b) => (b.updated_at ?? "").localeCompare(a.updated_at ?? ""))
}

// railLeavesOut says what the rail leaves to the Attention page: the items
// that are for information only, and the kinds its settings hide. Empty when
// it leaves nothing out.
export function railLeavesOut(hidden: number, fyi: number): string {
  return [
    fyi > 0 ? `${fyi} for information` : "",
    hidden > 0 ? `${hidden} ${hidden === 1 ? "kind" : "kinds"} hidden here` : "",
  ].filter(Boolean).join(" · ")
}

// The pages that keep a fold of their own: Mission Control, folded until the
// operator opens the rail there. Any other shares one, open until folded.
export type RailPage = "" | "mission"

const FOLDED_KEY = "legato:rail-folded"
const foldedKey = (page: RailPage) => page ? `${FOLDED_KEY}:${page}` : FOLDED_KEY

// railPage is whose fold a page has. The bare /attention only leads to
// Mission Control.
export function railPage(pathname: string, search: string): RailPage {
  if (pathname === "/mission" || pathname.startsWith("/mission/")) return "mission"
  return pathname === "/attention" && new URLSearchParams(search).get("view") !== "all" ? "mission" : ""
}

// Whether the rail is folded on a page, in this browser.
export function readRailFolded(page: RailPage = ""): boolean {
  try {
    const kept = window.localStorage.getItem(foldedKey(page))
    return kept === null ? page !== "" : kept === "1"
  } catch {
    return page !== ""
  }
}

export function writeRailFolded(folded: boolean, page: RailPage = "") {
  try {
    if (folded === (page !== "")) window.localStorage.removeItem(foldedKey(page))
    else window.localStorage.setItem(foldedKey(page), folded ? "1" : "0")
  } catch {
    // Without storage the rail is as the page has it each time.
  }
}

// shortAge says how long ago an item changed: now, 4m, 2h, 3d. Attention's
// times are SQLite's, UTC without a zone.
export function shortAge(iso: string, now = Date.now()): string {
  const normal = /[zZ]|[+-]\d\d:?\d\d$/.test(iso) ? iso : iso.replace(" ", "T") + "Z"
  const minutes = Math.floor((now - new Date(normal).getTime()) / 60000)
  if (!Number.isFinite(minutes) || minutes < 1) return "now"
  if (minutes < 60) return `${minutes}m`
  const hours = Math.floor(minutes / 60)
  if (hours < 24) return `${hours}h`
  return `${Math.floor(hours / 24)}d`
}
