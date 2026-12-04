import { apiFetch } from "./api"
import type { Approval } from "./approvals"
import type { AttentionAction, AttentionItem } from "./attention"
import type { PeerApproval } from "./reeve"

// The tone of an item's kind: the colour of its word and icon. Colour is
// never the only cue: the kind's word and its own icon say it too.
export type NeedsYouTone = "needs" | "question" | "error" | "done" | "plain"

// The kinds an item of Attention is drawn as, each with its own
// word and icon (lucide names, resolved by the row).
export type NeedsYouKind =
  | "approval" | "action" | "question" | "done" | "other"
  | "waiting" | "error" | "failed" | "gate" | "plan" | "design" | "review" | "merge" | "legato"
  | "brief" | "stopped" | "stalled" | "home" | "away" | "alert"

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
  design: { word: "Design", tone: "question" },
  review: { word: "Review", tone: "done" },
  merge: { word: "Merge", tone: "needs" },
  legato: { word: "Legato", tone: "plain" },
  brief: { word: "Brief", tone: "done" },
  stopped: { word: "Stopped", tone: "needs" },
  stalled: { word: "Stalled", tone: "error" },
  home: { word: "Bring home", tone: "done" },
  away: { word: "Away", tone: "needs" },
  alert: { word: "Alert", tone: "error" },
}

// How each signal kind is drawn; any other is Legato's. The work's decisions
// are work_<kind>; the kinds they replaced are of an older server.
const signalKinds: Partial<Record<string, NeedsYouKind>> = {
  approval: "approval",
  work_question: "question",
  work_approval: "approval",
  work_plan: "plan",
  work_design: "design",
  work_brief: "brief",
  work_gate: "gate",
  work_manual_step: "gate",
  work_stuck_review: "stopped",
  work_merge: "merge",
  work_review: "review",
  work_bring_home: "home",
  work_stall: "stalled",
  work_cycle: "stalled",
  work_away: "away",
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

// needsYouKind is how an Attention item is drawn: an alert as one, any other
// by its signal kind.
export function needsYouKind(item: Pick<AttentionItem, "signal_kind" | "tier">): NeedsYouKind {
  if (item.tier === "alert") return "alert"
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
// groups its settings show, in the order served, each with its rail_group; how many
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
  return { items: served(body.items ?? []), hidden: body.hidden_groups ?? 0, fyi: body.fyi ?? 0, hiddenNames: body.hidden_names ?? [], snoozeSeconds: body.snooze_seconds }
}

// served is the items in the server's order, the same for every client; of an
// older server, which ranks none, the newest first.
export function served(items: AttentionItem[]): AttentionItem[] {
  if (items.every((item) => item.rank !== undefined)) return items
  return [...items].sort((a, b) => (b.updated_at ?? "").localeCompare(a.updated_at ?? ""))
}

// What an agent waits for the operator's word on now.
const asks = new Set(["approval", "operator_question", "operator_action", "work_question", "work_approval"])

// isDecision says an item is a decision of a work item which has no record of
// its own: it is made as Mission Control makes it.
export function isDecision(item: Pick<AttentionItem, "producer" | "no_dismiss">): boolean {
  return item.producer === "work" && item.no_dismiss === true
}

// The parts of the all-items list, in the order the server has them.
export type AttentionSection = "asked" | "decisions" | "alerts" | "rest" | "fyi"

export function attentionSection(item: AttentionItem): AttentionSection {
  if (item.tier === "alert") return "alerts"
  if (item.tier === "fyi") return "fyi"
  if (asks.has(item.signal_kind)) return "asked"
  return item.producer === "work" ? "decisions" : "rest"
}

// A row of the stream: an item, an approval with its controls (item is its
// entry in the list, once it has one), or a paired instance's.
export type StreamRow =
  | { kind: "item"; item: AttentionItem }
  | { kind: "approval"; approval: Approval; item?: AttentionItem }
  | { kind: "peer"; peer: PeerApproval }

// streamRows puts the approvals where they are served. One the list does not
// have yet is new, so it leads; one that is decided already is none. A paired
// instance's are asked now as well, after what is asked here.
export function streamRows(items: AttentionItem[], approvals: Approval[], peers: PeerApproval[]): StreamRow[] {
  const entries = new Map(items.filter((item) => item.producer === "approvals").map((item) => [item.source_key, item]))
  const asked: StreamRow[] = approvals.filter((approval) => !entries.has(approval.id)).map((approval) => ({ kind: "approval", approval }))
  const rest: StreamRow[] = []
  for (const item of items) {
    const row = rowOf(item, approvals)
    if (row) (row.kind === "approval" || asksNow(item) ? asked : rest).push(row)
  }
  return [...asked, ...peers.map((peer): StreamRow => ({ kind: "peer", peer })), ...rest]
}

// asksNow says an item is among those the order opens with, of a server that
// has one.
const asksNow = (item: AttentionItem) => item.rank !== undefined && attentionSection(item) === "asked"

function rowOf(item: AttentionItem, approvals: Approval[]): StreamRow | null {
  if (item.producer !== "approvals") return { kind: "item", item }
  const approval = approvals.find((each) => each.id === item.source_key)
  return approval ? { kind: "approval", approval, item } : null
}

// counted is how many entries there are, in words.
export const counted = (count: number) => `${count} in Attention`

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
  } catch { // codeeval-ignore lost-errors/empty-handler: storage can throw; the rail is then as the page has it each time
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
