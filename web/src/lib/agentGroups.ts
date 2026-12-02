import type { AgentInfo } from "./agentWire"
import { glanceSection } from "./agentStage"
import { taskEntries, taskListOrder, taskRanked, type TaskEntry } from "./agentTasks"

// One group of the agent list: its tasks, then its agents in the order the
// list draws them. name is null for the agents in no group.
export interface AgentGroupBlock {
  name: string | null
  agents: AgentInfo[]
  // Its tasks, those that need the operator first (taskRanked).
  entries: TaskEntry[]
  // How many of its agents need the operator: waiting on them, or in error.
  needsYou: number
}

function groupName(agent: AgentInfo): string | null {
  return agent.group?.trim() || null
}

// The group a task is listed in: its primary's (an agent of a run's own task
// may be in another group than the card it joined).
function entryGroup(entry: TaskEntry): string | null {
  return groupName(entry.kind === "single" ? entry.agent : entry.primary)
}

function entryAgents(entry: TaskEntry): AgentInfo[] {
  return entry.kind === "single" ? [entry.agent] : entry.slots.map((slot) => slot.agent)
}

// agentGroupLayout lists agents by group: the known groups (the defaults,
// then those made here) even when empty, then the other groups in use in
// name order, then the agents in no group. Inside a group the agents of one
// task stay together, the tasks that need the operator first.
export function agentGroupLayout(agents: AgentInfo[], known: string[], options: { withUngrouped?: boolean } = {}): AgentGroupBlock[] {
  const names = [...new Set(known.map((name) => name.trim()).filter(Boolean))]
  const entries = taskEntries(agents)
  const inUse = [...new Set(entries.map(entryGroup).filter((name): name is string => Boolean(name) && !names.includes(name!)))]
  inUse.sort((a, b) => a.localeCompare(b))
  const block = (name: string | null): AgentGroupBlock => {
    const mine = taskRanked(entries.filter((entry) => entryGroup(entry) === name))
    const members = mine.flatMap(entryAgents)
    return {
      name,
      agents: members,
      entries: mine,
      needsYou: members.filter((agent) => glanceSection(agent) === "needs-you").length,
    }
  }
  const blocks = [...names, ...inUse].map(block)
  const ungrouped = block(null)
  if (ungrouped.agents.length > 0 || options.withUngrouped) blocks.push(ungrouped)
  return blocks
}

// groupedListOrder is the order a grouped list draws its agents in, the one
// the number keys switch by: collapsed groups draw none, and a collapsed task
// draws one row.
export function groupedListOrder(
  blocks: AgentGroupBlock[],
  isCollapsed: (name: string | null) => boolean,
  isTaskCollapsed: (key: string) => boolean = () => false,
): AgentInfo[] {
  return blocks.filter((block) => !isCollapsed(block.name)).flatMap((block) => taskListOrder(block.entries, isTaskCollapsed))
}

// hasGroups says whether any agent is in a group, which makes the grouped
// list the default.
export function hasGroups(agents: AgentInfo[]): boolean {
  return agents.some((agent) => Boolean(agent.group?.trim()))
}
