import { describe, expect, it } from "vitest"
import type { AgentInfo } from "../agentWire"
import { agentGroupLayout, groupedListOrder } from "../agentGroups"

function agent(task_id: string, activity: string, group?: string): AgentInfo {
  return {
    id: 1, task_id, task_title: task_id, tmux_session: `legato-${task_id}`, command: "claude", agent_kind: "claude-code",
    status: "running", activity, started_at: "2026-11-12T00:00:00Z", working_seconds: 0, waiting_seconds: 0, error_seconds: 0,
    ...(group ? { group } : {}),
  }
}

describe("agentGroupLayout", () => {
  it("lists the known groups, then the other groups in use by name, then Ungrouped", () => {
    const layout = agentGroupLayout(
      [agent("a", "working", "Zeta"), agent("b", "working", "Alpha"), agent("c", "working"), agent("d", "working", "Tooling")],
      ["Tickets", "Tooling"],
    )
    expect(layout.map((block) => block.name)).toEqual(["Tickets", "Tooling", "Alpha", "Zeta", null])
    expect(layout[0].agents).toEqual([])
    expect(layout.at(-1)!.agents.map((a) => a.task_id)).toEqual(["c"])
  })

  it("ranks the tasks inside a group and counts those that need the operator", () => {
    const [block] = agentGroupLayout(
      [agent("idle", "", "G"), agent("busy", "working", "G"), agent("asks", "waiting", "G"), agent("failed", "error", "G")],
      [],
    )
    expect(block.agents.map((a) => a.task_id)).toEqual(["failed", "asks", "idle", "busy"])
    expect(block.entries.map((entry) => entry.kind)).toEqual(["single", "single", "single", "single"])
    expect(block.needsYou).toBe(2)
  })

  it("leaves Ungrouped out when it is empty, unless asked for it", () => {
    const agents = [agent("a", "working", "G")]
    expect(agentGroupLayout(agents, []).map((b) => b.name)).toEqual(["G"])
    expect(agentGroupLayout(agents, [], { withUngrouped: true }).map((b) => b.name)).toEqual(["G", null])
  })
})

describe("agentGroupLayout with tasks", () => {
  it("keeps a task's agents together, in the group of its primary", () => {
    const main = { ...agent("c", "working", "One"), card_task_id: "c", slot: "main" }
    const step = { ...agent("run", "waiting", "Two"), run_card: { task_id: "c", key: "LEG-1", title: "Card" } }
    const layout = agentGroupLayout([step, main, agent("x", "working", "Two")], ["One", "Two"])
    expect(layout[0].entries.map((entry) => entry.kind)).toEqual(["group"])
    expect(layout[0].agents.map((a) => a.task_id)).toEqual(["c", "run"])
    expect(layout[0].needsYou).toBe(1)
    expect(layout[1].agents.map((a) => a.task_id)).toEqual(["x"])
  })
})

describe("groupedListOrder", () => {
  it("is the order shown, without the agents of collapsed groups", () => {
    const layout = agentGroupLayout([agent("a", "working", "One"), agent("b", "working", "Two"), agent("c", "waiting")], ["One", "Two"])
    expect(groupedListOrder(layout, (name) => name === "Two").map((a) => a.task_id)).toEqual(["a", "c"])
  })

  it("draws a collapsed task as one row, its open target", () => {
    const main = { ...agent("c", "working", "One"), card_task_id: "c", slot: "main" }
    const reviewer = { ...agent("c_reviewer", "waiting", "One"), card_task_id: "c", slot: "reviewer" }
    const layout = agentGroupLayout([main, reviewer], ["One"])
    expect(groupedListOrder(layout, () => false).map((a) => a.task_id)).toEqual(["c", "c_reviewer"])
    expect(groupedListOrder(layout, () => false, (key) => key === "c").map((a) => a.task_id)).toEqual(["c_reviewer"])
  })
})
