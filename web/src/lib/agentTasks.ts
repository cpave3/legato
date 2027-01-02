import type { AgentInfo } from "./agentWire"
import type { CardWork } from "./card-work-types"
import { glanceOrder, glanceSection, type GlanceSection } from "./agentStage"
import { formatAgentTime, stateSeconds } from "./agentList"
import { isOperatorShell } from "./operatorShell"

// The agents of one task listed together: an author and its reviewer, a
// refine run's author and its goldfish, a run's step agent and the card's own,
// a swarm's conductor and workers. One agent alone is a single and draws as
// it always has.

// One agent of a task group, with the name its row goes by.
export interface TaskSlot {
  agent: AgentInfo
  label: string
}

export interface TaskSingle {
  kind: "single"
  agent: AgentInfo
}

export interface TaskGroup {
  kind: "group"
  // What the agents share (taskGroupKey), and how the header names it: the
  // card's key when the agents joined it through a run.
  key: string
  displayKey: string
  title: string
  work?: CardWork
  // Primary first, then by when they started: never by what they are doing.
  slots: TaskSlot[]
  primary: AgentInfo
  // The slot that places the group and speaks for it when collapsed.
  pressing: AgentInfo
  // What choosing the group opens: what needs the operator, else the primary.
  openTarget: AgentInfo
  rank: number
  needsYou: number
  hasError: boolean
  // The longest time in its state of a slot that has not ended.
  time: string
  swarm: boolean
}

export type TaskEntry = TaskSingle | TaskGroup

// taskGroupKey is what an agent shares with the other agents of its task:
// the card a run is for, a swarm's parent, the card of a named slot, else
// its own task.
export function taskGroupKey(agent: AgentInfo): string {
  return agent.run_card?.task_id || agent.parent_task_id || agent.card_task_id || agent.task_id
}

// slotLabel is an agent's name within its task group.
export function slotLabel(agent: AgentInfo): string {
  if (agent.role === "conductor") return "conductor"
  if (agent.parent_task_id && agent.role) return agent.role
  if (agent.slot && agent.slot !== "main") return agent.slot
  if (agent.run_card) return "workflow"
  return "main"
}

// rank orders agents by how much they need the operator: by glance section,
// and within Needs you an error before a wait.
export function agentRank(agent: AgentInfo): number {
  const section = glanceSection(agent)
  const base = glanceOrder.indexOf(section) * 2
  return section === "needs-you" && agent.activity !== "error" ? base + 1 : base
}

function entryAgent(entry: TaskEntry): AgentInfo {
  return entry.kind === "single" ? entry.agent : entry.pressing
}

// entrySection is the section an entry is listed in: its pressing slot's.
export function entrySection(entry: TaskEntry): GlanceSection {
  return glanceSection(entryAgent(entry))
}

export function entryRank(entry: TaskEntry): number {
  return entry.kind === "single" ? agentRank(entry.agent) : entry.rank
}

function startedAt(agent: AgentInfo): number {
  const time = Date.parse(agent.started_at)
  return Number.isNaN(time) ? Number.POSITIVE_INFINITY : time
}

function byStart(a: AgentInfo, b: AgentInfo): number {
  return startedAt(a) - startedAt(b) || a.task_id.localeCompare(b.task_id)
}

function choosePrimary(agents: AgentInfo[]): AgentInfo {
  const named = (label: string) => agents.find((agent) => slotLabel(agent) === label)
  return named("main") ?? named("author") ?? named("conductor") ?? [...agents].sort(byStart)[0]
}

function makeGroup(key: string, members: AgentInfo[]): TaskGroup {
  const primary = choosePrimary(members)
  const ordered = [primary, ...members.filter((agent) => agent !== primary).sort(byStart)]
  const slots = ordered.map((agent) => ({ agent, label: slotLabel(agent) }))
  // The lowest rank; a tie goes to the slot drawn first. Your own shell
  // never speaks for the card while it has an agent.
  const agents = ordered.filter((agent) => !isOperatorShell(agent))
  const ranked = agents.length > 0 ? agents : ordered
  const pressing = ranked.reduce((best, agent) => (agentRank(agent) < agentRank(best) ? agent : best))
  const pressingSection = glanceSection(pressing)
  const viaRun = members.find((agent) => agent.run_card?.task_id === key)?.run_card
  const live = ranked.filter((agent) => glanceSection(agent) !== "ended")
  return {
    kind: "group",
    key,
    displayKey: viaRun?.key || key,
    title: primary.task_title || viaRun?.title || ordered.find((agent) => agent.task_title)?.task_title || "",
    work: primary.work ?? ordered.find((agent) => agent.work)?.work,
    slots,
    primary,
    pressing,
    openTarget: pressingSection === "needs-you" || pressingSection === "your-turn" ? pressing : primary,
    rank: agentRank(pressing),
    needsYou: ordered.filter((agent) => glanceSection(agent) === "needs-you").length,
    hasError: ordered.some((agent) => agent.activity === "error"),
    time: formatAgentTime(Math.max(0, ...live.map(stateSeconds))),
    swarm: members.some((agent) => agent.role === "conductor") || members.every((agent) => Boolean(agent.parent_task_id)),
  }
}

// taskEntries gathers agents by task, in the order the pressing slot (or the
// single agent) came in. The Reeve is never listed.
export function taskEntries(agents: AgentInfo[]): TaskEntry[] {
  const byKey = new Map<string, AgentInfo[]>()
  for (const agent of agents) {
    if (agent.reeve) continue
    const key = taskGroupKey(agent)
    byKey.set(key, [...(byKey.get(key) ?? []), agent])
  }
  const entries: { entry: TaskEntry; index: number }[] = []
  for (const [key, members] of byKey) {
    const entry: TaskEntry = members.length === 1 ? { kind: "single", agent: members[0] } : makeGroup(key, members)
    entries.push({ entry, index: agents.indexOf(entryAgent(entry)) })
  }
  return entries.sort((a, b) => a.index - b.index).map(({ entry }) => entry)
}

// taskRanked lists entries by how much they need the operator, then as they came.
export function taskRanked(entries: TaskEntry[]): TaskEntry[] {
  return entries
    .map((entry, index) => ({ entry, index }))
    .sort((a, b) => entryRank(a.entry) - entryRank(b.entry) || a.index - b.index)
    .map(({ entry }) => entry)
}

export interface TaskSection {
  section: GlanceSection
  entries: TaskEntry[]
  // The agents in this state, wherever they are drawn.
  count: number
}

// taskSections lists the entries under what their pressing slot is doing, as
// the agent list by status shows them. A section with nothing placed in it
// is left out.
export function taskSections(agents: AgentInfo[]): TaskSection[] {
  const entries = taskEntries(agents)
  const listed = agents.filter((agent) => !agent.reeve && !isOperatorShell(agent))
  return glanceOrder
    .map((section) => ({
      section,
      entries: entries.filter((entry) => entrySection(entry) === section),
      count: listed.filter((agent) => glanceSection(agent) === section).length,
    }))
    .filter((section) => section.entries.length > 0)
}

// taskListOrder is the order rows are drawn in, which the number keys follow:
// every slot of an open group, the open target of a collapsed one.
export function taskListOrder(entries: TaskEntry[], isCollapsed: (key: string) => boolean): AgentInfo[] {
  return entries.flatMap((entry) => {
    if (entry.kind === "single") return [entry.agent]
    return isCollapsed(entry.key) ? [entry.openTarget] : entry.slots.map((slot) => slot.agent)
  })
}

// taskGroupOf is the group an agent is drawn in, if any.
export function taskGroupOf(agents: AgentInfo[], taskId: string | null | undefined): TaskGroup | undefined {
  if (!taskId) return undefined
  return taskEntries(agents).find((entry): entry is TaskGroup => entry.kind === "group" && entry.slots.some((slot) => slot.agent.task_id === taskId))
}

// agentListOrder is the order the agent list by status shows, the one the
// number keys switch by: a status group folded away has none.
export function agentListOrder(
  agents: AgentInfo[],
  isCollapsed: (key: string) => boolean = () => false,
  isFolded: (section: GlanceSection) => boolean = () => false,
): AgentInfo[] {
  return taskListOrder(taskSections(agents).filter((section) => !isFolded(section.section)).flatMap((section) => section.entries), isCollapsed)
}

// nextSlot is the agent after taskId among its task's agents, wrapping; null
// when its task has one agent.
export function nextSlot(agents: AgentInfo[], taskId: string | null): string | null {
  const group = taskGroupOf(agents, taskId)
  if (!group) return null
  const index = group.slots.findIndex((slot) => slot.agent.task_id === taskId)
  return group.slots[(index + 1) % group.slots.length].agent.task_id
}
