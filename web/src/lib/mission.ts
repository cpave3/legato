import { shortAge } from "./needsYou"
import type { WorkItemAgent } from "./workItem"
import type { WorkBlockGroup, WorkItem, WorkLane, WorkLoad, WorkSource, WorkUnblocked, WorkView } from "./workItems"

// Mission Control's rows (LEG-743): what GET /api/work-items says, put in the
// lanes as the page draws them. Nothing here says what state an item is in;
// a lane's count is of the rows made here, so the two never differ.

// A group of the Blocked lane: what clears it, with the items it frees that
// no group before it has. An item is a row of one group only; also are those
// it frees that are no rows of this group.
export interface MissionGroup {
  id: string
  // The lane of the item it waits for, "" for one Legato has no item of.
  lane: string
  key?: string
  label: string
  unblocks: number
  rows: { item: WorkItem; through: boolean }[]
  also: WorkUnblocked[]
}

export interface Mission {
  asOf?: string
  needs: WorkItem[]
  may: WorkItem[]
  stalled: WorkItem[]
  groups: MissionGroup[]
  moving: WorkItem[]
  done: WorkItem[]
  counts: Record<WorkLane, string>
  // The engine missed its sweep: nothing here is current.
  late: boolean
  // The sources past their budgets, but for the engine's own.
  behind: WorkSource[]
  // Nothing needs the operator, for sure.
  clear: boolean
}

const own = ["agents", "runs"]

export function buildMission(view: WorkView): Mission {
  const byId = new Map(view.items.map((item) => [item.task_id, item]))
  const pick = (ids: string[]) => ids.map((id) => byId.get(id)).filter((item): item is WorkItem => item !== undefined)
  const lane = (name: WorkLane) => view.items.filter((item) => item.lane === name)
  const needs = pick(view.needs_you.items)
  const ranked = new Set(view.needs_you.items)
  // An item of the lane in neither list is there as one that may.
  const listed = pick(view.needs_you.may_need_you)
  const may = [...listed, ...lane("needs_you").filter((item) => !ranked.has(item.task_id) && !listed.includes(item))]
  const stalled = lane("stalled").sort((a, b) => Number(!a.stall?.nudge) - Number(!b.stall?.nudge) || a.key.localeCompare(b.key))
  const moving = lane("moving").sort(newest)
  const done = lane("done").sort(newest)
  const late = engineLate(view.sources)
  return {
    asOf: view.as_of, needs, may, stalled, moving, done, late,
    groups: blockedGroups(lane("blocked"), view.blocked),
    behind: sourcesBehind(view.sources),
    clear: view.needs_you.certain && needs.length + may.length === 0,
    counts: {
      needs_you: may.length ? `${needs.length}–${needs.length + may.length}` : `${needs.length}${view.needs_you.certain ? "" : "+"}`,
      stalled: String(stalled.length), blocked: String(lane("blocked").length), moving: String(moving.length), done: String(done.length),
    },
  }
}

function newest(a: WorkItem, b: WorkItem): number {
  return timeOf(b.last_progress_at) - timeOf(a.last_progress_at) || a.key.localeCompare(b.key)
}

function timeOf(iso?: string): number {
  return (iso && Date.parse(iso)) || 0
}

// blockedGroups puts each blocked item in the first group that frees it, and
// those no group has in one of their own.
function blockedGroups(blocked: WorkItem[], groups: WorkBlockGroup[]): MissionGroup[] {
  const left = new Map(blocked.map((item) => [item.task_id, item]))
  const out: MissionGroup[] = []
  for (const group of groups) {
    const rows: MissionGroup["rows"] = []
    const also: WorkUnblocked[] = []
    for (const freed of group.unblocks.items) {
      const item = left.get(freed.task_id)
      if (item) {
        left.delete(freed.task_id)
        rows.push({ item, through: !freed.direct })
      } else also.push(freed)
    }
    if (rows.length) {
      out.push({ id: `${group.predicate}:${group.target}`, lane: group.of?.lane ?? "", key: group.of?.key, label: group.label, unblocks: group.unblocks.count, rows, also })
    }
  }
  if (left.size) {
    out.push({ id: "rest", lane: "", label: "something else", unblocks: 0, rows: [...left.values()].map((item) => ({ item, through: false })), also: [] })
  }
  return out
}

// The words of a state, beside its colour.
const stateWords: Record<string, string> = {
  needs_decision: "Needs you", ready_to_merge: "Ready to merge", needs_review: "Needs your review", blocked: "Blocked",
  stalled_nudge: "Needs a nudge", stalled_healing: "Healing itself", in_review: "In review", landing: "Landing", building: "Building", done: "Done", parked: "Parked",
}

export function stateText(item: Pick<WorkItem, "state" | "pass">): string {
  if (item.state === "in_review" && item.pass) return `Review pass ${item.pass}`
  return stateWords[item.state] ?? item.state.replaceAll("_", " ")
}

export const laneWords: Record<string, string> = { needs_you: "Needs you", stalled: "Stalled", blocked: "Blocked", moving: "Moving", done: "Done" }

// itemLastKnown says a row rests on a source past its budget.
export function itemLastKnown(item: Pick<WorkItem, "decision" | "behind">): boolean {
  return item.decision ? item.decision.last_known === true : item.behind.length > 0
}

// Where a decision's button goes: outside Legato, or a page of this one. A
// path in the decision of a card away on a worker is the worker's, not ours,
// so the button opens the card.
export function decisionHref(item: Pick<WorkItem, "task_id" | "decision" | "worker">, decision = item.decision): { external: string } | { path: string } | null {
  const target = decision?.target ?? ""
  if (target.startsWith("/") && !target.startsWith("//")) {
    const here = !item.worker || decision?.kind === "bring_home" || decision?.kind === "away"
    return { path: here ? target : cardPath(item.task_id) }
  }
  return target.startsWith("https://") && URL.canParse(target) ? { external: new URL(target).href } : null
}

export function cardPath(taskId: string): string {
  return `/board?highlight_task=${encodeURIComponent(taskId)}`
}

// missionPath is an item's own page.
export function missionPath(taskId: string): string {
  return `/mission/${encodeURIComponent(taskId)}`
}

// engineLate says the engine missed its sweep: nothing it says is current.
export function engineLate(sources: WorkSource[]): boolean {
  return sources.some((source) => own.includes(source.name) && source.behind)
}

// The sources past their budgets, but for the engine's own.
export function sourcesBehind(sources: WorkSource[]): WorkSource[] {
  return sources.filter((source) => source.behind && !own.includes(source.name))
}

// checkLabel is the button of a row that may need the operator.
export function checkLabel(item: Pick<WorkItem, "decision">): string {
  const pull = /\/pull\/(\d+)/.exec(item.decision?.target ?? "")
  return pull ? `Check #${pull[1]}` : "Check"
}

// badge is the Needs you count: "1+" while some rows are last known.
export function missionBadge(count?: { min: number; max: number }): string | undefined {
  if (!count || count.max === 0) return undefined
  return count.max > count.min ? `${count.min}+` : count.min > 99 ? "99+" : String(count.min)
}

// clock is a time of day: 16:21, with seconds 16:21:08; the day too, of
// another day than now's.
export function clock(iso: string | undefined, now: number, seconds = false): string {
  const at = new Date(iso ?? "")
  if (Number.isNaN(at.getTime())) return "–"
  const pad = (n: number) => String(n).padStart(2, "0")
  const time = `${pad(at.getHours())}:${pad(at.getMinutes())}${seconds ? `:${pad(at.getSeconds())}` : ""}`
  if (at.toDateString() === new Date(now).toDateString()) return time
  return `${at.toLocaleDateString(undefined, { day: "numeric", month: "short" })} ${time}`
}

// agoText is how long ago: 40s ago, 24m ago.
export function agoText(iso: string | undefined, now: number): string {
  const seconds = Math.max(0, Math.floor((now - timeOf(iso)) / 1000))
  if (seconds < 60) return `${seconds}s ago`
  if (seconds < 3600) return `${Math.floor(seconds / 60)}m ago`
  if (seconds < 86_400) return `${Math.floor(seconds / 3600)}h ago`
  return `${Math.floor(seconds / 86_400)}d ago`
}

// age is how long something has waited, short: now, 4m, 2h, 3d; "" where
// that is not known.
export function age(iso: string | undefined, now: number): string {
  return timeOf(iso) ? shortAge(iso!, now) : ""
}

// knownAt is when what a row rests on was last read: its oldest source that
// is behind.
export function knownAt(item: WorkItem, sources: WorkSource[]): string | undefined {
  return sources.filter((source) => source.behind && item.behind.includes(source.name) && (source.name !== "worker" || source.of === item.worker?.instance_id))
    .map((source) => source.read_at ?? "").sort()[0] || item.as_of
}

const gigabytes = (bytes: number) => (bytes / 1024 ** 3).toFixed(bytes < 10 * 1024 ** 3 ? 1 : 0)

// machineText is the machine's memory and load: "12 of 31 GB free · load 2.1
// on 8 CPUs", "" where neither can be read.
export function machineText(load?: WorkLoad): string {
  return [
    load?.memory ? `${gigabytes(load.memory.available_bytes)} of ${gigabytes(load.memory.total_bytes)} GB free` : "",
    load?.load_average ? `load ${load.load_average.one.toFixed(1)}${load.cpus ? ` on ${load.cpus} CPUs` : ""}` : "",
  ].filter(Boolean).join(" · ")
}

// sourceNotice is what to know of a source that is behind; names are the
// workers' by instance.
export function sourceNotice(source: WorkSource, now: number, names: Record<string, string> = {}): { title: string; detail: string } {
  const as = source.read_at ? `as they were at ${clock(source.read_at, now)}` : "as last known"
  const said = (read: string, never: string) => source.read_at ? `${read} at ${clock(source.read_at, now)}.` : `${never}.`
  if (source.name === "github") {
    return { title: said("GitHub was last read", "GitHub has not been read yet"), detail: `Pull requests and checks are ${as}. Agents, runs and review loops are current.` }
  }
  if (source.name === "worker") {
    const name = names[source.of ?? ""] ?? "A worker"
    return { title: said(`${name} was last heard`, `${name} has not been heard yet`), detail: `The cards on it are ${as}.` }
  }
  const name = source.of ?? source.name
  return { title: said(`${name} was last read`, `${name} has not been read yet`), detail: `Its tickets are ${as}.` }
}

export function workerNames(items: WorkItem[]): Record<string, string> {
  return Object.fromEntries(items.flatMap((item) => item.worker ? [[item.worker.instance_id, item.worker.name]] : []))
}

export type MissionTab = WorkLane | "untied"

const validTabs: Record<string, MissionTab> = {
  needs: "needs_you",
  needs_you: "needs_you",
  stalled: "stalled",
  blocked: "blocked",
  moving: "moving",
  done: "done",
  untied: "untied",
}

// missionTab resolves the active lane tab from the URL (?lane=), defaulting to needs_you.
export function missionTab(param: string | null): MissionTab {
  return (param && validTabs[param]) || "needs_you"
}

// decisionContext trims words that merely restate the row's action verb or
// target (e.g. "#511 is ready to merge" beside "Merge #511"), keeping every
// distinct fact the state engine reported.
export function decisionContext(item: Pick<WorkItem, "title" | "reason" | "decision">): string {
  const raw = (item.decision?.reason || item.reason || "").trim()
  const kind = item.decision?.kind
  if (!raw || !kind) return raw

  if (kind === "merge") {
    if (/^#\d+ is ready to merge$/i.test(raw)) return "Ready"
    const despite = /^#\d+ is mergeable,\s*(?:but\s+)?(.+)$/i.exec(raw)
    if (despite) return despite[1]
    return raw
  }

  if (kind === "review") {
    const only = /^#\d+ waits only for a required review(?:\s*\((.+)\))?$/i.exec(raw)
    if (only) return only[1] ? `Waits for required review (${only[1]})` : "Waits for required review"
    return raw
  }

  if (kind === "brief") {
    const gate = /^The review waits for you to work through its brief:\s*(.+)$/i.exec(raw)
    if (gate) return `${gate[1]}, holds review gate`
    const open = /^The review brief has (.+?) for you$/i.exec(raw)
    if (open) return open[1]
    return raw
  }

  if (kind === "plan") {
    const verdict = /^The (?:plan|design) "(.+)" waits for your verdict$/i.exec(raw)
    if (verdict) {
      return item.title && verdict[1].toLowerCase() === item.title.toLowerCase()
        ? "Waits for verdict"
        : `"${verdict[1]}" waits for verdict`
    }
    return raw
  }

  if (kind === "approval") {
    const approval = /^Waits for your approval:\s*(.+)$/i.exec(raw)
    if (approval) return `Approval: ${approval[1]}`
    return raw
  }

  return raw
}

// movingDetail omits redundant boilerplate when the state word ("Building")
// already states that the agent is working.
export function movingDetail(item: Pick<WorkItem, "state" | "reason">): string {
  const raw = (item.reason ?? "").trim()
  if (!raw) return ""
  if (item.state === "building" && /^(?:The agent is working|An agent works)$/i.test(raw)) return ""
  return raw
}

// drawerAgent resolves an item's live agent (preferring the primary slot) or
// reports that its agent has ended (LEG-799).
export function drawerAgent(agents: WorkItemAgent[]): { state: "live"; agent: WorkItemAgent } | { state: "ended"; agent: WorkItemAgent } | { state: "none" } {
  const running = agents.filter((agent) => agent.status === "running" && agent.agent_id)
  if (running.length > 0) {
    const preferred = running.find((agent) => agent.role === "main")
      ?? running.find((agent) => agent.role === "author")
      ?? running.find((agent) => agent.role === "conductor")
      ?? running[0]
    return { state: "live", agent: preferred }
  }
  const ended = agents.find((agent) => agent.status === "ended" || agent.ended_at)
  if (ended) return { state: "ended", agent: ended }
  return { state: "none" }
}
