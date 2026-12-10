import { cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { AgentSidebar } from "../AgentSidebar"
import type { AgentInfo } from "../../lib/agentWire"
import type { CardWork } from "../../lib/card-work-types"

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useToast", () => ({ useToast: () => ({ addToast: vi.fn() }) }))

function agent(task_id: string, fields: Partial<AgentInfo> = {}): AgentInfo {
  return {
    id: 1, task_id, task_title: `Title of ${task_id}`, tmux_session: `legato-${task_id}`, command: "claude", agent_kind: "claude-code",
    status: "running", activity: "working", started_at: "2026-12-01T10:00:00Z", working_seconds: 600, waiting_seconds: 0, error_seconds: 0,
    ...fields,
  }
}

const work: CardWork = { task_id: "LEG-742", key: "LEG-742", state: "moving", lane: "moving", behind: [] } as unknown as CardWork
const author = (fields: Partial<AgentInfo> = {}) =>
  agent("LEG-742", { card_task_id: "LEG-742", slot: "main", task_title: "Group agents by task", stage: "implementing", work, ...fields })
const reviewer = (fields: Partial<AgentInfo> = {}) =>
  agent("LEG-742_reviewer", { card_task_id: "LEG-742", slot: "reviewer", task_title: "Group agents by task", agent_kind: "codex", started_at: "2026-12-01T11:00:00Z", ...fields })

function sidebar(agents: AgentInfo[], props: Partial<Parameters<typeof AgentSidebar>[0]> = {}) {
  return render(<AgentSidebar agents={agents} selectedId={null} onSelect={() => {}} onSpawn={() => {}} {...props} />)
}

const header = () => screen.getByRole("button", { name: /^(?:Claude Code|Codex)?LEG-742, 2 agents/ })

beforeEach(() => localStorage.clear())
afterEach(cleanup)

describe("AgentSidebar task groups", () => {
  it("names the task once in a header and lists each agent by its slot, the primary first", () => {
    sidebar([reviewer(), author()])
    expect(within(header()).getByText("LEG-742")).toBeTruthy()
    expect(within(header()).getByRole("img", { name: "2 agents" })).toBeTruthy()
    expect(screen.getAllByText("Group agents by task")).toHaveLength(1)
    const slots = screen.getAllByRole("button").map((button) => button.getAttribute("data-agent")).filter(Boolean)
    expect(slots).toEqual(["LEG-742", "LEG-742_reviewer"])
    const review = screen.getByRole("button", { name: "reviewer, LEG-742_reviewer, Codex" })
    // One line a slot (LEG-873): its name, marks, activity and time; the tool in its tooltip.
    expect(within(review).getByText("reviewer")).toBeTruthy()
    expect(review.title.split("\n")).toContain("Codex, terminal session")
  })

  it("draws a task with one agent as it always has", () => {
    sidebar([agent("solo", { run_card: { task_id: "c", key: "LEG-5", title: "Card" } })])
    expect(screen.queryByRole("button", { name: /agents/ })).toBeNull()
    const row = screen.getByRole("button", { name: /^(?:Claude Code|Codex)?solo/ })
    expect(within(row).getByText("Title of solo")).toBeTruthy()
    expect(row.title.split("\n")).toContain("For LEG-5: Card")
  })

  it("places the task under its most pressing agent's state, counting agents by their own", () => {
    sidebar([author(), reviewer({ activity: "waiting", waiting_seconds: 180 }), agent("solo")])
    const needs = screen.getByRole("region", { name: "Needs you" })
    expect(within(needs).getByRole("heading").textContent).toBe("Needs you, 1")
    expect(within(needs).getByRole("button", { name: /^(?:Claude Code|Codex)?LEG-742, 2 agents, 1 needs you/ })).toBeTruthy()
    const working = screen.getByRole("region", { name: "Working" })
    expect(within(working).getByRole("heading").textContent).toBe("Working, 2")
    expect(within(working).queryByRole("button", { name: /^(?:Claude Code|Codex)?LEG-742/ })).toBeNull()
  })

  it("opens what needs the operator from the header, else the primary", () => {
    const onSelect = vi.fn()
    const { unmount } = sidebar([author(), reviewer({ activity: "waiting" })], { onSelect })
    fireEvent.click(header())
    expect(onSelect).toHaveBeenLastCalledWith("LEG-742_reviewer")
    unmount()
    sidebar([author(), reviewer()], { onSelect })
    fireEvent.click(header())
    expect(onSelect).toHaveBeenLastCalledWith("LEG-742")
  })

  it("collapses to the header with one merged strip and who needs the operator, remembered", () => {
    sidebar([
      author({ state_timeline: ["working", "", "working"] }),
      reviewer({ activity: "error", error_seconds: 240, state_timeline: ["", "waiting", "error"] }),
    ], { selectedId: "LEG-742" })
    expect(within(header()).queryByRole("img", { name: /^Recent activity/ })).toBeNull()
    fireEvent.click(screen.getByRole("button", { name: "Collapse LEG-742" }))
    expect(screen.queryByRole("button", { name: "reviewer, LEG-742_reviewer, Codex" })).toBeNull()
    const strip = within(header()).getByRole("img", { name: /^Recent activity/ })
    expect([...strip.querySelectorAll("[data-state]")].map((cell) => cell.getAttribute("data-state"))).toEqual(["working", "waiting", "error"])
    expect(within(header()).getByRole("img", { name: "reviewer: Stopped on an error" }).className).toContain("text-lw-error")
    // The agent in view is inside: the header shows it.
    expect(header().parentElement?.className).toContain("bg-lw-selected")
    expect(JSON.parse(localStorage.getItem("legato:agent-tasks:collapsed")!)).toEqual(["LEG-742"])
    cleanup()

    sidebar([author(), reviewer()])
    expect(screen.getByRole("button", { name: "Expand LEG-742" }).getAttribute("aria-expanded")).toBe("false")
  })

  it("puts the task's work in the header's tooltip, and marks a decision there", () => {
    sidebar([author(), reviewer({ work })])
    expect(screen.queryAllByTestId("work-line")).toHaveLength(0)
    expect(header().title.split("\n")).toContain("moving")
    cleanup()
    const review = { ...work, state: "needs_review", lane: "needs_you", reason: "#12 waits only on you" } as CardWork
    sidebar([author({ activity: "idle", glance: "your_turn", work: review }), reviewer()])
    expect(within(header()).getByRole("img", { name: "Needs your review: #12 waits only on you" })).toBeTruthy()
  })

  it("numbers each agent of an open task and a collapsed task once", () => {
    localStorage.setItem("legato:agent-tasks:collapsed", JSON.stringify(["P"]))
    sidebar([
      author(), reviewer(),
      agent("P", { parent_task_id: "P", role: "conductor" }), agent("w1", { parent_task_id: "P", role: "scope-a" }),
      agent("solo"),
    ], { modifierHeld: true })
    expect(within(screen.getByRole("button", { name: "main, LEG-742, Claude Code" })).getByText("1")).toBeTruthy()
    expect(within(screen.getByRole("button", { name: "reviewer, LEG-742_reviewer, Codex" })).getByText("2")).toBeTruthy()
    expect(within(screen.getByRole("button", { name: /^(?:Claude Code|Codex)?P, 2 agents/ })).getByText("3")).toBeTruthy()
    expect(within(screen.getByRole("button", { name: /^(?:Claude Code|Codex)?solo/ })).getByText("4")).toBeTruthy()
  })

  it("keeps a swarm together under one header, the conductor first, each worker with the swarm's menu", () => {
    sidebar([
      agent("worker-a", { parent_task_id: "P", role: "backend" }),
      agent("solo"),
      agent("P", { parent_task_id: "P", role: "conductor", task_title: "Swarm task" }),
    ])
    const swarm = screen.getByRole("button", { name: /^(?:Claude Code|Codex)?P, 2 agents/ })
    expect(within(swarm).getByRole("img", { name: "Swarm of 2 agents" })).toBeTruthy()
    const order = screen.getAllByRole("button").map((button) => button.getAttribute("data-agent")).filter(Boolean)
    // Placed where its pressing agent (the conductor, both working) came.
    expect(order).toEqual(["solo", "P", "worker-a"])
    expect(screen.getByTitle("Swarm conductor")).toBeTruthy()
    const worker = screen.getByRole("button", { name: "backend, worker-a, Claude Code" })
    expect(worker.parentElement!.querySelectorAll("button").length).toBeGreaterThan(1)
  })

  it("selects a slot on a click and reports its right click", () => {
    const onSelect = vi.fn()
    const onAgentContextMenu = vi.fn()
    sidebar([author(), reviewer()], { onSelect, onAgentContextMenu, selectedId: "LEG-742_reviewer" })
    const review = screen.getByRole("button", { name: "reviewer, LEG-742_reviewer, Codex" })
    expect(review.parentElement?.className).toContain("bg-lw-selected")
    expect(header().parentElement?.className).not.toContain("bg-lw-selected")
    fireEvent.click(review)
    expect(onSelect).toHaveBeenCalledWith("LEG-742_reviewer")
    fireEvent.contextMenu(review, { clientX: 5, clientY: 6 })
    expect(onAgentContextMenu.mock.calls[0][0].task_id).toBe("LEG-742_reviewer")
  })
})
