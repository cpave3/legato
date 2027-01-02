import { describe, expect, it } from "vitest"
import type { AgentInfo } from "../agentWire"
import { slotLabel, taskEntries, taskGroupKey, taskListOrder, taskRanked, taskSections, type TaskGroup } from "../agentTasks"

function agent(task_id: string, fields: Partial<AgentInfo> = {}): AgentInfo {
  return {
    id: 1, task_id, task_title: `Title of ${task_id}`, tmux_session: `legato-${task_id}`, command: "claude", agent_kind: "claude-code",
    status: "running", activity: "working", started_at: "2026-12-01T10:00:00Z", working_seconds: 0, waiting_seconds: 0, error_seconds: 0,
    ...fields,
  }
}

const reviewer = (card: string, fields: Partial<AgentInfo> = {}) =>
  agent(`${card}_reviewer`, { card_task_id: card, slot: "reviewer", task_title: `Title of ${card}`, started_at: "2026-12-01T11:00:00Z", ...fields })

function groups(agents: AgentInfo[]): TaskGroup[] {
  return taskEntries(agents).filter((entry): entry is TaskGroup => entry.kind === "group")
}

describe("taskGroupKey", () => {
  it("takes the run's card, then the swarm, then the card of a slot, then the agent's own task", () => {
    expect(taskGroupKey(agent("run1", { run_card: { task_id: "LEG-1", key: "LEG-1", title: "t" }, parent_task_id: "p", card_task_id: "c" }))).toBe("LEG-1")
    expect(taskGroupKey(agent("w1", { parent_task_id: "p", card_task_id: "c" }))).toBe("p")
    expect(taskGroupKey(agent("c_reviewer", { card_task_id: "c", slot: "reviewer" }))).toBe("c")
    expect(taskGroupKey(agent("solo"))).toBe("solo")
  })
})

describe("slotLabel", () => {
  it("names a conductor, a worker's role, a named slot, a run's step and the main slot", () => {
    expect(slotLabel(agent("p", { parent_task_id: "p", role: "conductor" }))).toBe("conductor")
    expect(slotLabel(agent("w", { parent_task_id: "p", role: "scope-a" }))).toBe("scope-a")
    expect(slotLabel(reviewer("c"))).toBe("reviewer")
    expect(slotLabel(agent("c", { card_task_id: "c", slot: "main" }))).toBe("main")
    expect(slotLabel(agent("r", { run_card: { task_id: "c", key: "c", title: "t" } }))).toBe("workflow")
    expect(slotLabel(agent("c"))).toBe("main")
  })
})

describe("taskEntries", () => {
  it("draws one agent alone as a single, and never groups the Reeve", () => {
    const entries = taskEntries([agent("solo"), agent("reeve", { reeve: true }), agent("other")])
    expect(entries.map((entry) => entry.kind)).toEqual(["single", "single"])
    expect(entries.map((entry) => entry.kind === "single" && entry.agent.task_id)).toEqual(["solo", "other"])
  })

  it("puts an author and its reviewer under the card, the main slot first", () => {
    const [group] = groups([reviewer("LEG-742"), agent("LEG-742", { card_task_id: "LEG-742", slot: "main" })])
    expect(group.key).toBe("LEG-742")
    expect(group.displayKey).toBe("LEG-742")
    expect(group.title).toBe("Title of LEG-742")
    expect(group.slots.map((slot) => slot.label)).toEqual(["main", "reviewer"])
    expect(group.primary.task_id).toBe("LEG-742")
  })

  it("joins a run's step agent to the card the run is for, shown by the card's key", () => {
    const [group] = groups([
      agent("run-task", { run_card: { task_id: "abcd1234", key: "LEG-9", title: "The card" }, task_title: "Run task" }),
      agent("abcd1234", { task_title: "" }),
    ])
    expect(group.key).toBe("abcd1234")
    expect(group.displayKey).toBe("LEG-9")
    expect(group.title).toBe("The card")
    expect(group.slots.map((slot) => slot.label)).toEqual(["main", "workflow"])
  })

  it("takes the author as primary when there is no main slot, then the conductor, then the earliest", () => {
    const author = agent("c_author", { card_task_id: "c", slot: "author", started_at: "2026-12-01T12:00:00Z" })
    const goldfish = agent("c_goldfish", { card_task_id: "c", slot: "goldfish", started_at: "2026-12-01T09:00:00Z" })
    expect(groups([goldfish, author])[0].primary.task_id).toBe("c_author")

    const conductor = agent("p", { parent_task_id: "p", role: "conductor", started_at: "2026-12-01T12:00:00Z" })
    const worker = agent("w", { parent_task_id: "p", role: "scope-a", started_at: "2026-12-01T09:00:00Z" })
    const swarm = groups([worker, conductor])[0]
    expect(swarm.primary.task_id).toBe("p")
    expect(swarm.swarm).toBe(true)

    const early = agent("c_triage", { card_task_id: "c", slot: "triage", started_at: "2026-12-01T08:00:00Z" })
    expect(groups([goldfish, early])[0].primary.task_id).toBe("c_triage")
  })

  it("keeps the slots in one order whatever they are doing", () => {
    const main = agent("c", { card_task_id: "c", slot: "main" })
    const order = (activity: string) => groups([reviewer("c", { activity }), agent("c_b", { card_task_id: "c", slot: "briefer", started_at: "2026-12-01T10:30:00Z" }), main])[0]
      .slots.map((slot) => slot.agent.task_id)
    expect(order("working")).toEqual(["c", "c_b", "c_reviewer"])
    expect(order("waiting")).toEqual(["c", "c_b", "c_reviewer"])
  })

  it("presses with the slot in error before one waiting, and opens what needs you, else the primary", () => {
    const main = agent("c", { card_task_id: "c", slot: "main", activity: "waiting" })
    const failed = reviewer("c", { activity: "error", error_seconds: 120 })
    const group = groups([main, failed])[0]
    expect(group.pressing.task_id).toBe("c_reviewer")
    expect(group.openTarget.task_id).toBe("c_reviewer")
    expect(group.needsYou).toBe(2)
    expect(group.hasError).toBe(true)

    const calm = groups([agent("c", { card_task_id: "c", slot: "main" }), reviewer("c", { status: "ended" })])[0]
    expect(calm.pressing.task_id).toBe("c")
    expect(calm.openTarget.task_id).toBe("c")
    expect(calm.needsYou).toBe(0)
  })

  it("times the group by its longest running slot", () => {
    const group = groups([
      agent("c", { card_task_id: "c", slot: "main", working_seconds: 600 }),
      reviewer("c", { activity: "waiting", waiting_seconds: 1800 }),
      agent("c_old", { card_task_id: "c", slot: "critic", status: "ended", working_seconds: 99999 }),
    ])[0]
    expect(group.time).toBe("30m")
  })
})

describe("taskSections", () => {
  it("places a group in its pressing slot's section and counts agents by their own", () => {
    const sections = taskSections([
      agent("solo"),
      agent("c", { card_task_id: "c", slot: "main" }),
      reviewer("c", { activity: "waiting" }),
    ])
    expect(sections.map((section) => section.section)).toEqual(["needs-you", "working"])
    expect(sections[0].entries.map((entry) => entry.kind)).toEqual(["group"])
    expect(sections[0].count).toBe(1)
    expect(sections[1].entries.map((entry) => entry.kind)).toEqual(["single"])
    // The main slot works, inside the group drawn under Needs you.
    expect(sections[1].count).toBe(2)
  })

  it("keeps the order agents came in within a section, a group where its pressing slot came", () => {
    // Both slots work, so the primary (main, the last to come) presses.
    const sections = taskSections([agent("a"), agent("c_reviewer", { card_task_id: "c", slot: "reviewer" }), agent("b"), agent("c", { card_task_id: "c", slot: "main" }), agent("d")])
    expect(sections[0].entries.map((entry) => (entry.kind === "single" ? entry.agent.task_id : entry.key))).toEqual(["a", "b", "c", "d"])
  })
})

describe("taskRanked", () => {
  it("lists entries by their pressing slot, error before waiting, then as they came", () => {
    const ranked = taskRanked(taskEntries([agent("busy"), agent("asks", { activity: "waiting" }), agent("failed", { activity: "error" })]))
    expect(ranked.map((entry) => entry.kind === "single" && entry.agent.task_id)).toEqual(["failed", "asks", "busy"])
  })
})

describe("taskListOrder", () => {
  it("numbers each slot of an open group, the open target of a collapsed one, and each single", () => {
    const entries = taskEntries([
      agent("solo"),
      agent("c", { card_task_id: "c", slot: "main" }),
      reviewer("c", { activity: "waiting" }),
    ])
    expect(taskListOrder(entries, () => false).map((a) => a.task_id)).toEqual(["solo", "c", "c_reviewer"])
    expect(taskListOrder(entries, (key) => key === "c").map((a) => a.task_id)).toEqual(["solo", "c_reviewer"])
  })
})

describe("the operator's shell in a card's group", () => {
  const shell = (card: string) =>
    agent(`${card}_shell`, { card_task_id: card, slot: "shell", agent_kind: "shell", command: "zsh", activity: "", glance: "your_turn", started_at: "2026-12-01T12:00:00Z" })

  it("sits in the card's group as its shell slot, and never speaks for the card", () => {
    const [group] = groups([agent("c", { activity: "working" }), shell("c")])
    expect(group.slots.map((slot) => slot.label)).toEqual(["main", "shell"])
    expect(group.pressing.task_id).toBe("c")
    expect(group.openTarget.task_id).toBe("c")
    const sections = taskSections([agent("c", { activity: "working" }), shell("c")])
    expect(sections.map((section) => section.section)).toEqual(["working"])
    expect(sections[0].count).toBe(1)
  })

  it("is listed alone once the card's agent has gone, counted in no section", () => {
    const sections = taskSections([shell("c")])
    expect(sections).toHaveLength(1)
    expect(sections[0].count).toBe(0)
  })
})
