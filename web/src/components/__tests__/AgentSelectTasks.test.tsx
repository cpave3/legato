import { cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { AgentSelect } from "../AgentSelect"
import type { AgentInfo } from "../../lib/agentWire"

function agent(task_id: string, fields: Partial<AgentInfo> = {}): AgentInfo {
  return {
    id: 1, task_id, task_title: `Title of ${task_id}`, tmux_session: "", command: "claude", agent_kind: "claude-code",
    status: "running", activity: "working", started_at: "2026-12-01T10:00:00Z", working_seconds: 60, waiting_seconds: 0, error_seconds: 0,
    ...fields,
  }
}

const main = agent("LEG-742", { card_task_id: "LEG-742", slot: "main", task_title: "Group agents" })
const reviewer = agent("LEG-742_reviewer", {
  card_task_id: "LEG-742", slot: "reviewer", task_title: "Group agents", agent_kind: "codex",
  activity: "waiting", waiting_seconds: 180, started_at: "2026-12-01T11:00:00Z",
})
const solo = agent("solo", { task_title: "Solo work" })
const agents = [main, reviewer, solo]

const trigger = () => screen.getByRole("button", { name: /^Agent:/ })
const header = () => screen.getByRole("treeitem", { name: /^LEG-742, 2 agents/ })

beforeEach(() => localStorage.clear())
afterEach(cleanup)

describe("AgentSelect task groups", () => {
  it("names the slot of the agent in view and how many agents its task has", () => {
    render(<AgentSelect agents={agents} selectedId="LEG-742_reviewer" onSelect={() => {}} />)
    expect(trigger().getAttribute("aria-label")).toMatch(/, reviewer slot, 2 agents on this task$/)
    expect(within(trigger()).getByText("reviewer")).toBeTruthy()
  })

  it("lists a task's agents under its header in a tree, and counts tasks", () => {
    render(<AgentSelect agents={agents} selectedId="LEG-742_reviewer" onSelect={() => {}} />)
    fireEvent.click(trigger())
    expect(screen.getByRole("tree", { name: "Agents" })).toBeTruthy()
    expect(screen.getByText("3 agents on 2 tasks")).toBeTruthy()
    expect(header().getAttribute("aria-expanded")).toBe("true")
    const slot = screen.getByRole("treeitem", { name: "reviewer, LEG-742_reviewer" })
    expect(slot.getAttribute("aria-current")).toBe("true")
    expect(slot.title.split("\n")).toContain("Codex, terminal session")
    expect(within(screen.getByRole("tree")).getAllByText("Group agents")).toHaveLength(1)
  })

  it("opens what needs the operator from the header, and collapses from its chevron, keeping the list open", () => {
    const onSelect = vi.fn()
    render(<AgentSelect agents={agents} selectedId="solo" onSelect={onSelect} />)
    fireEvent.click(trigger())
    fireEvent.click(within(header()).getByTestId("task-chevron"))
    expect(header().getAttribute("aria-expanded")).toBe("false")
    expect(screen.queryByRole("treeitem", { name: /reviewer, / })).toBeNull()
    expect(within(header()).getByRole("img", { name: "reviewer: Waiting for your answer" })).toBeTruthy()
    expect(JSON.parse(localStorage.getItem("legato:agent-tasks:collapsed")!)).toEqual(["LEG-742"])
    fireEvent.click(header())
    expect(onSelect).toHaveBeenCalledWith("LEG-742_reviewer")
    expect(screen.queryByRole("tree")).toBeNull()
  })
})

describe("AgentSelect keyboard", () => {
  it("opens on the agent in view and moves through the rows with the arrows", async () => {
    const user = userEvent.setup()
    const onSelect = vi.fn()
    render(<AgentSelect agents={agents} selectedId="LEG-742_reviewer" onSelect={onSelect} />)
    trigger().focus()
    await user.keyboard("{ArrowDown}")
    const reviewerRow = screen.getByRole("treeitem", { name: "reviewer, LEG-742_reviewer" })
    expect(document.activeElement).toBe(reviewerRow)
    expect(reviewerRow.tabIndex).toBe(0)

    await user.keyboard("{ArrowLeft}")
    expect(document.activeElement).toBe(header())
    await user.keyboard("{ArrowLeft}")
    expect(header().getAttribute("aria-expanded")).toBe("false")
    await user.keyboard("{ArrowRight}")
    expect(header().getAttribute("aria-expanded")).toBe("true")
    await user.keyboard("{ArrowRight}")
    expect(document.activeElement).toBe(screen.getByRole("treeitem", { name: "main, LEG-742" }))

    await user.keyboard("{End}")
    expect(document.activeElement).toBe(screen.getByRole("treeitem", { name: /Title of solo|Solo work/ }))
    await user.keyboard("{Home}")
    expect(document.activeElement).toBe(header())

    await user.keyboard("{ArrowDown}{Enter}")
    expect(onSelect).toHaveBeenCalledWith("LEG-742")
    expect(screen.queryByRole("tree")).toBeNull()
    expect(document.activeElement).toBe(trigger())
  })

  it("jumps to a row by what is typed, and closes on Esc back to the trigger", async () => {
    const user = userEvent.setup()
    render(<AgentSelect agents={agents} selectedId="LEG-742" onSelect={() => {}} />)
    trigger().focus()
    await user.keyboard("{Enter}")
    expect(document.activeElement).toBe(screen.getByRole("treeitem", { name: "main, LEG-742" }))
    await user.keyboard("so")
    expect(document.activeElement).toBe(screen.getByRole("treeitem", { name: /Solo work/ }))
    await user.keyboard("{Escape}")
    expect(screen.queryByRole("tree")).toBeNull()
    expect(document.activeElement).toBe(trigger())
  })
})
